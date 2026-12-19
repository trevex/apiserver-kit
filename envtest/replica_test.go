// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/client-go/rest"

	"go.opendefense.cloud/kit/envtest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("an aggregated server under envtest", func() {
	It("sees the user's UID, through kube-apiserver and through a replica", func(ctx SpecContext) {
		// The example server answers /whoami with the user it authenticated.
		// envtest's admin is a client certificate, which has no UID: the
		// request impersonates a user that has one.
		cfg := rest.CopyConfig(env.GetRESTConfig())
		cfg.Impersonate = rest.ImpersonationConfig{UserName: "joe", UID: "uid-0", Groups: []string{"system:masters"}}
		got, _ := whoami(ctx, cfg, "/apis/foo.opendefense.cloud/v1alpha1/whoami")
		Expect(got.Username).To(Equal("joe"))
		Expect(got.UID).To(Equal("uid-0"), "kube-apiserver forwards X-Remote-Uid and the server reads it")

		replica, err := env.StartReplica()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(replica.Stop)
		cfg = replica.Config("jane", "uid-1", "team")
		got, _ = whoami(ctx, cfg, "/whoami")
		Expect(got.Username).To(Equal("jane"))
		Expect(got.UID).To(Equal("uid-1"))
		Expect(got.Groups).To(ContainElement("team"))
	})

	It("starts a replica with extra environment, and restarts it with the same", func(ctx SpecContext) {
		replica, err := env.StartReplica("FOO=1")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(replica.Stop)
		cfg := replica.Config("jane", "uid-1")
		_, foo := whoami(ctx, cfg, "/whoami")
		Expect(foo).To(Equal("1"), "a replica started with FOO=1 sees it")

		Expect(replica.Restart()).To(Succeed())
		_, foo = whoami(ctx, cfg, "/whoami")
		Expect(foo).To(Equal("1"), "a restarted replica keeps its environment")
	})
})

// whoami returns the user the server authenticated and its FOO variable.
func whoami(ctx context.Context, cfg *rest.Config, path string) (authenticationv1.UserInfo, string) {
	c, err := rest.HTTPClientFor(cfg)
	Expect(err).NotTo(HaveOccurred())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.Host, "/")+path, nil)
	Expect(err).NotTo(HaveOccurred())
	resp, err := c.Do(req)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		Fail(fmt.Sprintf("GET %s: %d %s", path, resp.StatusCode, body))
	}
	var u authenticationv1.UserInfo
	Expect(json.NewDecoder(resp.Body).Decode(&u)).To(Succeed())

	return u, resp.Header.Get("X-Example-Foo")
}

var _ = Describe("a replica's lifecycle", func() {
	It("retries on another port when its port was taken meanwhile", func(ctx SpecContext) {
		var lc net.ListenConfig
		taken, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(taken.Close)
		takenPort := taken.Addr().(*net.TCPAddr).Port
		orig := *envtest.PickPort
		DeferCleanup(func() { *envtest.PickPort = orig })
		first := true
		*envtest.PickPort = func(ctx context.Context) (int, error) {
			if first {
				first = false
				return takenPort, nil
			}

			return orig(ctx)
		}
		replica, err := env.StartReplica()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(replica.Stop)
		Expect(replica.Config("jane", "uid-1").Host).NotTo(HaveSuffix(fmt.Sprintf(":%d", takenPort)))
		_, _ = whoami(ctx, replica.Config("jane", "uid-1"), "/whoami")
	})

	It("is stopped with the environment's replicas", func(ctx SpecContext) {
		replica, err := env.StartReplica()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(replica.Stop)
		host := strings.TrimPrefix(replica.Config("jane", "uid-1").Host, "https://")
		Expect(env.StopReplicas()).To(Succeed())
		Eventually(func() error {
			var d net.Dialer
			c, err := d.DialContext(ctx, "tcp", host)
			if err == nil {
				_ = c.Close()
			}

			return err
		}).Should(HaveOccurred(), "nothing listens on a stopped replica's port")
		Expect(replica.Restart()).NotTo(Succeed(), "a stopped replica is not restarted")
	})
})

var _ = Describe("an aggregated server's decorated authorizer", func() {
	// The example's decorator denies the user example:denied every request.
	// The aggregated server's always-allowed groups (system:masters) and
	// paths (/healthz) still decide first.
	It("stays behind the always-allowed groups and paths", func(ctx SpecContext) {
		replica, err := env.StartReplica()
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(replica.Stop)
		Expect(status(ctx, replica.Config("example:denied", "u", "team"), "/apis/foo.opendefense.cloud/v1alpha1")).To(Equal(http.StatusForbidden),
			"the decorator denies example:denied")
		Expect(status(ctx, replica.Config("example:denied", "u", "system:masters"), "/apis/foo.opendefense.cloud/v1alpha1")).To(Equal(http.StatusOK),
			"system:masters is always allowed, ahead of the decorator")
		Expect(status(ctx, replica.Config("example:denied", "u", "team"), "/healthz")).To(Equal(http.StatusOK),
			"/healthz is always allowed, ahead of the decorator")
	})

	It("names the etcd its replicas share", func() {
		Expect(env.EtcdURL()).To(HavePrefix("http"))
	})
})

// status is the HTTP status of a GET of path with cfg.
func status(ctx context.Context, cfg *rest.Config, path string) int {
	client, err := rest.HTTPClientFor(cfg)
	Expect(err).NotTo(HaveOccurred())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.Host, "/")+path, nil)
	Expect(err).NotTo(HaveOccurred())
	resp, err := client.Do(req)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)

	return resp.StatusCode
}
