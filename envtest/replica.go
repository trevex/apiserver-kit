// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/ironcore-dev/controller-utils/buildutils"
	utilapiserver "github.com/ironcore-dev/ironcore/utils/envtest/apiserver"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport"
)

// Replica is another process of the aggregated server, on the same etcd,
// reached directly (not through kube-apiserver): requests present the
// front-proxy client certificate and the user headers, as kube-apiserver's
// aggregator does.
type Replica struct {
	env   *Environment
	cfg   *rest.Config
	opts  utilapiserver.Options
	host  string
	certs string

	mu     sync.Mutex
	server *utilapiserver.APIServer
}

// StartReplica starts a replica of the server Start started, with env
// (KEY=value entries) added to its process environment.
//
// ironcore's utilapiserver.Options has no environment, so the replica runs
// the server binary through env(1) as its Options.Command: the process is
// still started, health-checked and stopped by utilapiserver, with the same
// arguments as the main server's.
func (e *Environment) StartReplica(env ...string) (*Replica, error) {
	if e.cfg == nil {
		return nil, errors.New("the environment is not started")
	}
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); !ok || k == "" || strings.HasPrefix(k, "-") {
			return nil, fmt.Errorf("environment entry %q is no KEY=value", kv)
		}
	}
	bin, err := e.replicaBinary()
	if err != nil {
		return nil, err
	}
	envCmd, err := exec.LookPath("env")
	if err != nil {
		return nil, fmt.Errorf("a replica runs its server through env(1): %w", err)
	}
	install := e.ext.APIServiceInstallOptions
	// The port is picked free, then released for the server to bind: another
	// process may take it in between, so a server that exits before it is
	// healthy is retried on another port.
	var errs []error
	for range replicaStartAttempts {
		port, err := pickPort(context.Background())
		if err != nil {
			return nil, err
		}
		r := e.newReplica(append(append([]string{envCmd}, env...), bin), install.LocalServingHost, port)
		if err := r.start(); err != nil {
			errs = append(errs, fmt.Errorf("on port %d: %w", port, err))

			continue
		}
		e.trackReplica(r, true)

		return r, nil
	}

	return nil, fmt.Errorf("starting a replica: %w", errors.Join(errs...))
}

// replicaStartAttempts bounds StartReplica's retries on another port.
const replicaStartAttempts = 3

// pickPort returns a port that was free a moment ago.
var pickPort = func(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := l.Addr().(*net.TCPAddr).Port

	return port, l.Close()
}

func (e *Environment) newReplica(command []string, host string, port int) *Replica {
	install := e.ext.APIServiceInstallOptions

	return &Replica{
		env: e,
		cfg: e.cfg,
		opts: utilapiserver.Options{
			Command:     command,
			Args:        e.extraArgs,
			ETCDServers: []string{e.env.ControlPlane.Etcd.URL.String()},
			Host:        host,
			Port:        port,
			CertDir:     install.LocalServingCertDir,
			Stdout:      e.writer,
			Stderr:      e.writer,
		},
		host:  "https://" + net.JoinHostPort(host, strconv.Itoa(port)),
		certs: install.ClientCertDir,
	}
}

// replicaBinary builds the server once for every replica.
func (e *Environment) replicaBinary() (string, error) {
	e.replicaMu.Lock()
	defer e.replicaMu.Unlock()
	if e.replicaBin != "" {
		return e.replicaBin, nil
	}
	dir, err := os.MkdirTemp("", "apiserver-replica")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "apiserver")
	if err := buildutils.Build(e.mainPath, bin, buildutils.ModModeMod); err != nil {
		_ = os.RemoveAll(dir)

		return "", fmt.Errorf("building the replica's server: %w", err)
	}
	e.replicaBin = bin

	return bin, nil
}

func (r *Replica) start() error {
	s, err := utilapiserver.New(r.cfg, r.opts)
	if err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		_ = s.Stop()

		return err
	}
	r.server = s

	return nil
}

// Stop stops the replica; Environment.Stop stops every replica still
// running.
func (r *Replica) Stop() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.stopLocked()
}

func (r *Replica) stopLocked() error {
	if r.server == nil {
		return nil
	}
	err := r.server.Stop()
	r.server = nil
	r.env.trackReplica(r, false)

	return err
}

// Restart stops the replica and starts it again on the same port, with the
// same arguments and environment.
func (r *Replica) Restart() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.server == nil {
		return errors.New("the replica is stopped")
	}
	if err := r.stopLocked(); err != nil {
		return err
	}
	if err := r.start(); err != nil {
		return err
	}
	r.env.trackReplica(r, true)

	return nil
}

// trackReplica records a running replica, or forgets a stopped one.
func (e *Environment) trackReplica(r *Replica, running bool) {
	e.replicaMu.Lock()
	defer e.replicaMu.Unlock()
	if !running {
		delete(e.replicas, r)

		return
	}
	if e.replicas == nil {
		e.replicas = map[*Replica]struct{}{}
	}
	e.replicas[r] = struct{}{}
}

// StopReplicas stops every replica still running.
func (e *Environment) StopReplicas() error {
	e.replicaMu.Lock()
	running := make([]*Replica, 0, len(e.replicas))
	for r := range e.replicas {
		running = append(running, r)
	}
	e.replicaMu.Unlock()
	var errs []error
	for _, r := range running {
		errs = append(errs, r.Stop())
	}

	return errors.Join(errs...)
}

// Config reaches the replica as user (with uid and groups): the front-proxy
// client certificate kube-apiserver uses, and the X-Remote-* headers.
func (r *Replica) Config(name, uid string, groups ...string) *rest.Config {
	return &rest.Config{
		Host:     r.host,
		Insecure: true,                                 // the serving certificate is envtest's own, for the APIService
		CertFile: filepath.Join(r.certs, "client.crt"), // the front-proxy client certificate (ironcore's clientCertPath)
		KeyFile:  filepath.Join(r.certs, "client.key"),
		WrapTransport: func(rt http.RoundTripper) http.RoundTripper {
			return transport.NewAuthProxyRoundTripper(name, uid, groups, nil, rt)
		},
	}
}
