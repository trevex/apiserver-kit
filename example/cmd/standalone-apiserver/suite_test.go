// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package main_test

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/onsi/gomega/gexec"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"go.opendefense.cloud/kit/example/client-go/clientset/versioned"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	aliceToken   = "alice-token"   // foo:editors: everything
	veraToken    = "vera-token"    // foo:viewers: get, and list/watch bars only with labelSelector team=a
	malloryToken = "mallory-token" // claims system:masters: must be rejected at authentication
)

var host string // https://127.0.0.1:<port>

func TestStandaloneAPIServer(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Standalone API Server Suite")
}

var _ = BeforeSuite(func(ctx SpecContext) {
	etcd := &envtest.Etcd{Out: GinkgoWriter, Err: GinkgoWriter}
	Expect(etcd.Start()).To(Succeed())
	DeferCleanup(etcd.Stop)

	bin, err := gexec.Build("go.opendefense.cloud/kit/example/cmd/standalone-apiserver")
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(gexec.CleanupBuildArtifacts)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	port := l.Addr().(*net.TCPAddr).Port
	Expect(l.Close()).To(Succeed())
	host = fmt.Sprintf("https://127.0.0.1:%d", port)

	dir := GinkgoT().TempDir()
	cmd := exec.Command(bin,
		"--etcd-servers="+etcd.URL.String(),
		"--bind-address=127.0.0.1",
		fmt.Sprintf("--secure-port=%d", port),
		"--token="+aliceToken+"=alice/foo:editors",
		"--token="+veraToken+"=vera/foo:viewers",
		"--token="+malloryToken+"=mallory/system:masters",
	)
	// The self-signed serving certificate is written relative to the working
	// directory. No KUBECONFIG; in-cluster variables that point nowhere and no
	// ServiceAccount token: a server that tried to use either would not start.
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "KUBERNETES_SERVICE_HOST=127.0.0.1", "KUBERNETES_SERVICE_PORT=1"}
	session, err := gexec.Start(cmd, GinkgoWriter, GinkgoWriter)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { session.Terminate().Wait(30 * time.Second) })

	Eventually(func() (int, error) { code, _, err := get(ctx, aliceToken, "/readyz"); return code, err }).
		WithTimeout(time.Minute).WithPolling(250 * time.Millisecond).Should(Equal(http.StatusOK))
})

// get does a GET with token (none if empty) and returns the status and body.
func get(ctx context.Context, token, path string) (int, string, error) {
	return getWithHeader(ctx, token, path, nil)
}

// getWithHeader is get with extra request headers.
func getWithHeader(ctx context.Context, token, path string, header http.Header) (int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+path, nil)
	if err != nil {
		return 0, "", err
	}
	maps.Copy(req.Header, header)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // the example's self-signed certificate
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)

	return resp.StatusCode, string(body), err
}

func clientFor(token string) *versioned.Clientset {
	return versioned.NewForConfigOrDie(&rest.Config{Host: host, BearerToken: token, Insecure: true})
}
