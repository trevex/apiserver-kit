// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"context"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	genericoptions "k8s.io/apiserver/pkg/server/options"
	basecompatibility "k8s.io/component-base/compatibility"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// testBuilder is a builder for one toy group with a registry of its own, so
// newCommand can run more than once per process. Its options are preset so
// the self-signed serving certificate newCommand defaults goes to a temporary
// directory, not into the package directory.
func testBuilder() *Builder {
	s := runtime.NewScheme()
	gv := schema.GroupVersion{Group: "toy.example.com", Version: "v1"}
	metav1.AddToGroupVersion(s, gv)
	b := NewBuilder(s).WithComponentName("toy").WithGroupVersions(gv)
	b.componentGlobalsRegistry = basecompatibility.NewComponentGlobalsRegistry()
	b.recommendedOptions = genericoptions.NewRecommendedOptions("/registry", serializer.NewCodecFactory(s).LegacyCodec(gv))
	b.recommendedOptions.SecureServing.ServerCert.CertDirectory = GinkgoT().TempDir()

	return b
}

func mustCommand(b *Builder) *cobra.Command {
	cmd, err := b.newCommand(context.Background())
	Expect(err).NotTo(HaveOccurred())

	return cmd
}

var _ = Describe("an aggregated server (no WithStandalone)", func() {
	It("keeps delegated authn/authz, the core API client, the kube admission chain and APF", func() {
		b := testBuilder()
		cmd := mustCommand(b)
		for _, f := range []string{"authentication-kubeconfig", "authorization-kubeconfig", "kubeconfig", "enable-admission-plugins", "client-ca-file"} {
			Expect(cmd.Flags().Lookup(f)).NotTo(BeNil(), "flag --%s", f)
		}
		Expect(cmd.Flags().Lookup("enable-priority-and-fairness").DefValue).To(Equal("true"))
		Expect(b.recommendedOptions.Authentication).NotTo(BeNil())
		Expect(b.recommendedOptions.Authorization).NotTo(BeNil())
		Expect(b.recommendedOptions.CoreAPI).NotTo(BeNil())
		Expect(b.recommendedOptions.Admission).NotTo(BeNil())
	})
})
