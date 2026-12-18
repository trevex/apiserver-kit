// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package main_test

import (
	"net/http"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"go.opendefense.cloud/kit/example/api/foo/v1alpha1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("a standalone server", func() {
	It("is ready on etcd alone, with its loopback client working, no core informers and no APF", func(ctx SpecContext) {
		code, body, err := get(ctx, aliceToken, "/readyz?verbose")
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(http.StatusOK), body)
		Expect(body).To(ContainSubstring("[+]loopback ok"), "the loopback client listed through the server (§3.2 item 7)")
		Expect(body).NotTo(ContainSubstring("informer-sync"), "no core informers (§3.2 item 3)")
		Expect(body).NotTo(ContainSubstring("priority-and-fairness"), "no APF (§3.2 item 5)")
		Expect(body).To(ContainSubstring("max-in-flight-filter"))
	})

	It("rejects requests its authenticator does not authenticate", func(ctx SpecContext) {
		code, _, err := get(ctx, "", "/apis")
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(http.StatusUnauthorized))
	})

	It("rejects an authenticator's claim of the loopback identity", func(ctx SpecContext) {
		code, _, err := get(ctx, malloryToken, "/apis")
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(http.StatusUnauthorized))
	})

	DescribeTable("denies impersonating the loopback identity, even to a client its authorizer allows everything",
		func(ctx SpecContext, key, value string, want int) {
			h := http.Header{}
			h.Set("Impersonate-User", "bob")
			h.Set(key, value)
			code, body, err := getWithHeader(ctx, aliceToken, "/apis", h)
			Expect(err).NotTo(HaveOccurred())
			Expect(code).To(Equal(want), body)
		},
		Entry("the group system:masters", "Impersonate-Group", "system:masters", http.StatusForbidden),
		Entry("the user system:apiserver", "Impersonate-User", "system:apiserver", http.StatusForbidden),
		Entry("any other user and group (control)", "Impersonate-Group", "foo:editors", http.StatusOK),
	)

	It("authorizes with the custom authorizer, admits with the custom chain, and has no NamespaceLifecycle", func(ctx SpecContext) {
		alice := clientFor(aliceToken).FooV1alpha1()
		_, err := alice.Bars("no-such-namespace").Create(ctx, &v1alpha1.Bar{Name: "one", Labels: map[string]string{"team": "a"}}, metav1.CreateOptions{})
		Expect(err).NotTo(HaveOccurred(), "a namespace is a string: no Namespace object, no NamespaceLifecycle (§3.2 item 4)")

		_, err = alice.Bars("no-such-namespace").Create(ctx, &v1alpha1.Bar{Name: "forbidden"}, metav1.CreateOptions{})
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "the custom admission chain rejects it, got %v", err)
	})

	It("gives a custom authorizer the request's selectors (AuthorizeWithSelectors)", func(ctx SpecContext) {
		vera := clientFor(veraToken).FooV1alpha1().Bars("no-such-namespace")
		_, err := vera.List(ctx, metav1.ListOptions{})
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "no selector: got %v", err)
		_, err = vera.List(ctx, metav1.ListOptions{LabelSelector: "team in (a, b)"})
		Expect(apierrors.IsForbidden(err)).To(BeTrue(), "a weaker selector: got %v", err)
		list, err := vera.List(ctx, metav1.ListOptions{LabelSelector: "team=a"})
		Expect(err).NotTo(HaveOccurred())
		Expect(list.Items).To(HaveLen(1))
	})
})
