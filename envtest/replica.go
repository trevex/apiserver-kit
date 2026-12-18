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
	cfg    *rest.Config
	opts   utilapiserver.Options
	server *utilapiserver.APIServer
	host   string
	certs  string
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
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	install := e.ext.APIServiceInstallOptions
	r := &Replica{
		cfg: e.cfg,
		opts: utilapiserver.Options{
			Command:     append(append([]string{envCmd}, env...), bin),
			Args:        e.extraArgs,
			ETCDServers: []string{e.env.ControlPlane.Etcd.URL.String()},
			Host:        install.LocalServingHost,
			Port:        port,
			CertDir:     install.LocalServingCertDir,
			Stdout:      e.writer,
			Stderr:      e.writer,
		},
		host:  "https://" + net.JoinHostPort(install.LocalServingHost, strconv.Itoa(port)),
		certs: install.ClientCertDir,
	}
	if err := r.start(); err != nil {
		return nil, err
	}

	return r, nil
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

// Stop stops the replica.
func (r *Replica) Stop() error {
	if r.server == nil {
		return nil
	}
	err := r.server.Stop()
	r.server = nil

	return err
}

// Restart stops the replica and starts it again on the same port, with the
// same arguments and environment.
func (r *Replica) Restart() error {
	if r.server == nil {
		return errors.New("the replica is stopped")
	}
	if err := r.Stop(); err != nil {
		return err
	}

	return r.start()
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
