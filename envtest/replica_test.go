// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/client-go/rest"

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
