// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/spf13/cobra"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapiserver "k8s.io/apiserver/pkg/server"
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

func serializerFor() serializer.CodecFactory {
	return serializer.NewCodecFactory(runtime.NewScheme())
}

func allowAll() Standalone {
	return Standalone{
		Authentication: func(*genericapiserver.RecommendedConfig) (authenticator.Request, error) {
			return authenticator.RequestFunc(func(*http.Request) (*authenticator.Response, bool, error) {
				return &authenticator.Response{User: &user.DefaultInfo{Name: "alice", Groups: []string{"team"}}}, true, nil
			}), nil
		},
		Authorization: func(*genericapiserver.RecommendedConfig) (authorizer.Authorizer, authorizer.RuleResolver, error) {
			return authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
				return authorizer.DecisionNoOpinion, "", nil
			}), nil, nil
		},
	}
}

var _ = Describe("WithStandalone", func() {
	It("drops everything that needs a Kubernetes API server before flags and ApplyTo", func() {
		b := testBuilder().WithStandalone(allowAll())
		cmd := mustCommand(b)
		Expect(b.recommendedOptions.Authentication).To(BeNil(), "no delegated authentication (§3.2 item 1)")
		Expect(b.recommendedOptions.Authorization).To(BeNil(), "no delegated authorization (§3.2 item 1)")
		Expect(b.recommendedOptions.CoreAPI).To(BeNil(), "no kubeconfig, no in-cluster config, no core informers (§3.2 items 2, 3)")
		Expect(b.recommendedOptions.Admission).To(BeNil(), "no default kube admission plugins (§3.2 item 4)")
		Expect(b.recommendedOptions.Features.EnablePriorityAndFairness).To(BeFalse(), "no APF (§3.2 item 5)")
		for _, f := range []string{"authentication-kubeconfig", "authorization-kubeconfig", "kubeconfig", "enable-admission-plugins", "client-ca-file"} {
			Expect(cmd.Flags().Lookup(f)).To(BeNil(), "flag --%s", f)
		}
		Expect(cmd.Flags().Lookup("enable-priority-and-fairness").DefValue).To(Equal("false"))
	})

	DescribeTable("Execute rejects a standalone server",
		func(mutate func(*Builder)) {
			b := testBuilder()
			mutate(b)
			Expect(b.Execute()).NotTo(Equal(0))
		},
		Entry("without an authenticator", func(b *Builder) {
			s := allowAll()
			s.Authentication = nil
			b.WithStandalone(s)
		}),
		Entry("without an authorizer", func(b *Builder) {
			s := allowAll()
			s.Authorization = nil
			b.WithStandalone(s)
		}),
		Entry("with WithAdmissionPlugin", func(b *Builder) {
			b.WithStandalone(allowAll()).WithAdmissionPlugin("X", func(*admission.Plugins) {})
		}),
		Entry("with WithExtraAdmissionInitializers", func(b *Builder) {
			b.WithStandalone(allowAll()).WithExtraAdmissionInitializers(func(*genericapiserver.RecommendedConfig) (SharedInformerFactory, []admission.PluginInitializer, error) {
				return nil, nil, nil
			})
		}),
	)

	It("authorizes the loopback identity and the caller's authorizer, and installs the admission chain (§3.2 items 6, 7)", func() {
		chain := &testAdmission{}
		s := allowAll()
		s.Admission = func(*genericapiserver.RecommendedConfig) (admission.Interface, error) { return chain, nil }
		c := genericapiserver.NewRecommendedConfig(serializerFor())
		Expect(s.apply(c, nil)).To(Succeed())
		Expect(c.AdmissionControl).To(BeIdenticalTo(chain))

		loopback := &authorizer.AttributesRecord{User: &user.DefaultInfo{Name: user.APIServerUser, Groups: []string{user.SystemPrivilegedGroup}}, Verb: "list", ResourceRequest: true, Resource: "bars"}
		d, _, err := c.Authorization.Authorizer.Authorize(context.Background(), loopback)
		Expect(err).NotTo(HaveOccurred())
		Expect(d).To(Equal(authorizer.DecisionAllow))

		other := &authorizer.AttributesRecord{User: &user.DefaultInfo{Name: "alice"}, Verb: "list", ResourceRequest: true, Resource: "bars"}
		d, _, _ = c.Authorization.Authorizer.Authorize(context.Background(), other)
		Expect(d).To(Equal(authorizer.DecisionNoOpinion), "everything else is the caller's authorizer's decision")
	})

	It("denies impersonating the loopback identity even when the caller's authorizer allows it", func() {
		s := allowAll()
		s.Authorization = func(*genericapiserver.RecommendedConfig) (authorizer.Authorizer, authorizer.RuleResolver, error) {
			return authorizer.AuthorizerFunc(func(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
				return authorizer.DecisionAllow, "", nil
			}), nil, nil
		}
		c := genericapiserver.NewRecommendedConfig(serializerFor())
		Expect(s.apply(c, nil)).To(Succeed())
		alice := &user.DefaultInfo{Name: "alice"}
		for _, a := range []*authorizer.AttributesRecord{
			{User: alice, Verb: "impersonate", ResourceRequest: true, Resource: "groups", Name: user.SystemPrivilegedGroup},
			{User: alice, Verb: "impersonate", ResourceRequest: true, Resource: "users", Name: user.APIServerUser},
			{User: alice, Verb: "impersonate:user-info", ResourceRequest: true, APIGroup: "authentication.k8s.io", Resource: "groups", Name: user.SystemPrivilegedGroup},
			{User: alice, Verb: "impersonate:user-info", ResourceRequest: true, APIGroup: "authentication.k8s.io", Resource: "users", Name: user.APIServerUser},
		} {
			d, reason, err := c.Authorization.Authorizer.Authorize(context.Background(), a)
			Expect(err).NotTo(HaveOccurred())
			Expect(d).To(Equal(authorizer.DecisionDeny), "%s %s %s", a.Verb, a.Resource, a.Name)
			Expect(reason).To(ContainSubstring("reserved"))
		}
		for _, a := range []*authorizer.AttributesRecord{
			{User: alice, Verb: "impersonate", ResourceRequest: true, Resource: "groups", Name: "team"},
			{User: alice, Verb: "impersonate", ResourceRequest: true, Resource: "users", Name: "bob"},
			{User: alice, Verb: "get", ResourceRequest: true, Resource: "groups", Name: user.SystemPrivilegedGroup},
		} {
			d, _, err := c.Authorization.Authorizer.Authorize(context.Background(), a)
			Expect(err).NotTo(HaveOccurred())
			Expect(d).To(Equal(authorizer.DecisionAllow), "%s %s %s is the caller's decision", a.Verb, a.Resource, a.Name)
		}
	})

	It("rejects a standalone authenticator's response that claims the loopback identity", func() {
		for _, u := range []*user.DefaultInfo{
			{Name: user.APIServerUser},
			{Name: "mallory", Groups: []string{user.SystemPrivilegedGroup}},
		} {
			g := reservedIdentityGuard{authenticator.RequestFunc(func(*http.Request) (*authenticator.Response, bool, error) {
				return &authenticator.Response{User: u}, true, nil
			})}
			resp, ok, err := g.AuthenticateRequest(&http.Request{})
			Expect(err).To(HaveOccurred())
			Expect(ok).To(BeFalse())
			Expect(resp).To(BeNil())
		}
		g := reservedIdentityGuard{authenticator.RequestFunc(func(*http.Request) (*authenticator.Response, bool, error) {
			return nil, false, errors.New("no credentials")
		})}
		_, ok, err := g.AuthenticateRequest(&http.Request{})
		Expect(ok).To(BeFalse())
		Expect(err).To(MatchError("no credentials"))
	})
})

// testAdmission is an admission.Interface with an identity of its own.
type testAdmission struct{}

func (*testAdmission) Handles(admission.Operation) bool { return true }
