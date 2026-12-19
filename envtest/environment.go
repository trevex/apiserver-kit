// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ironcore-dev/controller-utils/buildutils"
	utilsenvtest "github.com/ironcore-dev/ironcore/utils/envtest"
	utilapiserver "github.com/ironcore-dev/ironcore/utils/envtest/apiserver"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

type ProcessArgs = utilapiserver.ProcessArgs

type Environment struct {
	cfg       *rest.Config
	env       *envtest.Environment
	ext       *utilsenvtest.EnvironmentExtensions
	k8sClient client.Client
	apiServer *utilapiserver.APIServer
	mainPath  string
	extraArgs ProcessArgs
	writer    io.Writer

	replicaMu  sync.Mutex
	replicaBin string
	replicas   map[*Replica]struct{}

	skipReadiness []schema.GroupVersionKind
}

func NewEnvironment(mainPath string, crdDirectoryPaths, apiServiceDirectoryPaths []string) (*Environment, error) {
	env := &envtest.Environment{
		CRDDirectoryPaths: crdDirectoryPaths,
	}
	ext := &utilsenvtest.EnvironmentExtensions{
		APIServiceDirectoryPaths:       apiServiceDirectoryPaths,
		ErrorIfAPIServicePathIsMissing: true,
	}

	return &Environment{
		env:      env,
		ext:      ext,
		mainPath: mainPath,
	}, nil
}

func (e *Environment) SetAPIServerExtraArgs(args ProcessArgs) {
	e.extraArgs = args
}

func (e *Environment) Start(scheme *runtime.Scheme, writer io.Writer) (client.Client, error) {
	// kube-apiserver forwards the user's UID to aggregated servers
	// (RemoteRequestHeaderUID, on by default since 1.33); a server reads it
	// only when the extension-apiserver-authentication ConfigMap names the
	// header, which kube-apiserver publishes from this flag. ironcore's
	// configureAPIServerAggregation sets the other requestheader flags and
	// keeps this one. An older kube-apiserver forwards no UID: the flag is
	// left out.
	if supportsUIDHeaders(kubeAPIServerVersion(e.env)) {
		e.env.ControlPlane.GetAPIServer().Configure().Set("requestheader-uid-headers", "X-Remote-Uid")
	}
	cfg, err := utilsenvtest.StartWithExtensions(e.env, e.ext)
	if err != nil {
		return nil, err
	}

	k8sClient, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, errors.Join(err, e.Stop())
	}

	apiServer, err := utilapiserver.New(cfg, utilapiserver.Options{
		MainPath:     e.mainPath,
		Args:         e.extraArgs,
		BuildOptions: []buildutils.BuildOption{buildutils.ModModeMod},
		ETCDServers:  []string{e.env.ControlPlane.Etcd.URL.String()},
		Host:         e.ext.APIServiceInstallOptions.LocalServingHost,
		Port:         e.ext.APIServiceInstallOptions.LocalServingPort,
		CertDir:      e.ext.APIServiceInstallOptions.LocalServingCertDir,
		Stdout:       writer,
		Stderr:       writer,
	})
	if err != nil {
		return nil, errors.Join(err, e.Stop())
	}

	if err := apiServer.Start(); err != nil {
		return nil, errors.Join(err, e.Stop())
	}

	e.cfg = cfg
	e.k8sClient = k8sClient
	e.apiServer = apiServer
	e.writer = writer

	return k8sClient, nil
}

func (e *Environment) Stop() error {
	err := e.StopReplicas()
	if e.apiServer != nil {
		err = errors.Join(err, e.apiServer.Stop())
	}
	if e.ext != nil {
		err = errors.Join(err, utilsenvtest.StopWithExtensions(e.env, e.ext))
	}
	if e.replicaBin != "" {
		err = errors.Join(err, os.RemoveAll(filepath.Dir(e.replicaBin)))
	}

	return err
}

func (e *Environment) WaitUntilReadyWithTimeout(timeout time.Duration) error {
	return utilsenvtest.WaitUntilAPIServicesReadyWithTimeout(timeout, e.ext, e.cfg, e.k8sClient, readinessScheme(e.k8sClient.Scheme(), e.skipReadiness))
}

func (e *Environment) GetRESTConfig() *rest.Config {
	return e.cfg
}

// EtcdURL is the URL of the etcd the server and its replicas share (for a
// test that writes or compacts etcd directly); "" before Start.
func (e *Environment) EtcdURL() string {
	if e.env.ControlPlane.Etcd == nil || e.env.ControlPlane.Etcd.URL == nil {
		return ""
	}

	return e.env.ControlPlane.Etcd.URL.String()
}
