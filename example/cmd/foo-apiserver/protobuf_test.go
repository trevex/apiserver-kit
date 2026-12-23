// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package main_test

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"

	"go.opendefense.cloud/kit/envtest"
	"go.opendefense.cloud/kit/example/api/foo/v1alpha1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("a type without a protobuf encoding", func() {
	ctx := envtest.Context()
	ns := SetupTest(ctx)

	It("is served as JSON to a client that prefers protobuf, as kube-controller-manager's do", func() {
		bar := &v1alpha1.Bar{Namespace: ns.Name, GenerateName: "test-"}
		Expect(k8sClient.Create(ctx, bar)).To(Succeed())

		cfg := rest.CopyConfig(testEnv.GetRESTConfig())
		cfg.APIPath, cfg.GroupVersion, cfg.NegotiatedSerializer = "/apis", &v1alpha1.SchemeGroupVersion, scheme.Codecs.WithoutConversion()
		c, err := rest.RESTClientFor(cfg)
		Expect(err).NotTo(HaveOccurred())
		const both = "application/vnd.kubernetes.protobuf,application/json"
		for _, req := range []*rest.Request{
			c.Get().Name(bar.Name),
			c.Get(),
			c.Delete().Body(&metav1.DeleteOptions{}),
		} {
			var contentType string
			res := req.Namespace(ns.Name).Resource("bars").SetHeader("Accept", both).Do(ctx).ContentType(&contentType)
			Expect(res.Error()).NotTo(HaveOccurred())
			Expect(contentType).To(Equal("application/json"))
		}
	})
})
