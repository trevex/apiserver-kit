// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/authorization/union"
	genericapiserver "k8s.io/apiserver/pkg/server"
	genericoptions "k8s.io/apiserver/pkg/server/options"
)

type fixed authorizer.Decision

func (f fixed) Authorize(context.Context, authorizer.Attributes) (authorizer.Decision, string, error) {
	return authorizer.Decision(f), "", nil
}

func (f fixed) ConditionsAwareAuthorize(ctx context.Context, a authorizer.Attributes) authorizer.ConditionsAwareDecision {
	return authorizer.ConditionsAwareDecisionFromParts(f.Authorize(ctx, a))
}

func (fixed) EvaluateConditions(context.Context, authorizer.ConditionsAwareDecision, authorizer.ConditionsData) (authorizer.Decision, string, error) {
	return authorizer.DecisionDeny, "", authorizer.ErrorConditionEvaluationNotSupported
}

func TestDecorateAuthorizationRunsInOrderOnTheAppliedAuthorizer(t *testing.T) {
	c := genericapiserver.NewRecommendedConfig(serializer.CodecFactory{})
	c.Authorization.Authorizer = fixed(authorizer.DecisionNoOpinion) // what ApplyTo installed
	var seen []string
	first := func(_ *genericapiserver.RecommendedConfig, a authorizer.Authorizer) (authorizer.Authorizer, error) {
		seen = append(seen, "first")
		if a != authorizer.Authorizer(fixed(authorizer.DecisionNoOpinion)) {
			t.Errorf("the first decorator got %v, want the applied authorizer", a)
		}

		return fixed(authorizer.DecisionDeny), nil
	}
	second := func(_ *genericapiserver.RecommendedConfig, a authorizer.Authorizer) (authorizer.Authorizer, error) {
		seen = append(seen, "second")
		if a != authorizer.Authorizer(fixed(authorizer.DecisionDeny)) {
			t.Errorf("the second decorator got %v, want the first's result", a)
		}

		return fixed(authorizer.DecisionAllow), nil
	}
	if err := decorateAuthorization(c, []AuthorizationDecorator{first, second}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] != "first" || seen[1] != "second" {
		t.Fatalf("decorators ran %v", seen)
	}
	d, _, _ := c.Authorization.Authorizer.Authorize(context.Background(), authorizer.AttributesRecord{User: &user.DefaultInfo{Name: "u"}})
	if d != authorizer.DecisionAllow {
		t.Fatalf("decision %v, want the last decorator's", d)
	}
}

func TestDecorateAuthorizationFailsOnErrorOrNil(t *testing.T) {
	c := genericapiserver.NewRecommendedConfig(serializer.CodecFactory{})
	c.Authorization.Authorizer = fixed(authorizer.DecisionNoOpinion)
	boom := func(*genericapiserver.RecommendedConfig, authorizer.Authorizer) (authorizer.Authorizer, error) {
		return nil, errors.New("boom")
	}
	if err := decorateAuthorization(c, []AuthorizationDecorator{boom}); err == nil {
		t.Fatal("an error must fail")
	}
	none := func(*genericapiserver.RecommendedConfig, authorizer.Authorizer) (authorizer.Authorizer, error) {
		return nil, nil
	}
	if err := decorateAuthorization(c, []AuthorizationDecorator{none}); err == nil {
		t.Fatal("a nil authorizer must fail")
	}
}

func TestWithAuthorizationDecoratorIgnoresNil(t *testing.T) {
	b := NewBuilder(nil).WithAuthorizationDecorator(nil)
	if len(b.authorizationDecorators) != 0 {
		t.Fatal("a nil decorator must not be added")
	}
}

// prepend is the README's decorator: mine ahead of the existing authorizer.
func prepend(mine authorizer.Authorizer) AuthorizationDecorator {
	return func(_ *genericapiserver.RecommendedConfig, a authorizer.Authorizer) (authorizer.Authorizer, error) {
		return union.New(
			union.NamedAuthorizer{AuthorizerName: "mine", Authorizer: mine},
			union.NamedAuthorizer{AuthorizerName: "existing", Authorizer: a},
		)
	}
}

func TestPrependedAuthorizerStaysBehindTheStandaloneGuards(t *testing.T) {
	s := &Standalone{
		Authentication: func(*genericapiserver.RecommendedConfig) (authenticator.Request, error) {
			return authenticator.RequestFunc(func(*http.Request) (*authenticator.Response, bool, error) { return nil, false, nil }), nil
		},
		Authorization: func(*genericapiserver.RecommendedConfig) (authorizer.Authorizer, authorizer.RuleResolver, error) {
			return fixed(authorizer.DecisionNoOpinion), nil, nil
		},
	}
	c := genericapiserver.NewRecommendedConfig(serializer.CodecFactory{})
	if err := s.apply(c, []AuthorizationDecorator{prepend(fixed(authorizer.DecisionAllow))}); err != nil {
		t.Fatal(err)
	}
	alice := &user.DefaultInfo{Name: "alice"}
	for _, a := range []*authorizer.AttributesRecord{
		{User: alice, Verb: "impersonate", ResourceRequest: true, Resource: "groups", Name: user.SystemPrivilegedGroup},
		{User: alice, Verb: "impersonate", ResourceRequest: true, Resource: "users", Name: user.APIServerUser},
	} {
		if d, _, _ := c.Authorization.Authorizer.Authorize(context.Background(), a); d != authorizer.DecisionDeny {
			t.Errorf("impersonating %s %q through a prepended authorizer: %v, want Deny", a.Resource, a.Name, d)
		}
	}
	if d, _, _ := c.Authorization.Authorizer.Authorize(context.Background(), &authorizer.AttributesRecord{User: alice, Verb: "get", ResourceRequest: true, Resource: "bars"}); d != authorizer.DecisionAllow {
		t.Errorf("the prepended authorizer decides the rest: %v", d)
	}
	// The loopback identity stays ahead of a denying decorator.
	cd := genericapiserver.NewRecommendedConfig(serializer.CodecFactory{})
	if err := s.apply(cd, []AuthorizationDecorator{prepend(fixed(authorizer.DecisionDeny))}); err != nil {
		t.Fatal(err)
	}
	loopback := &authorizer.AttributesRecord{User: &user.DefaultInfo{Name: user.APIServerUser, Groups: []string{user.SystemPrivilegedGroup}}, Verb: "list", ResourceRequest: true, Resource: "bars"}
	if d, _, _ := cd.Authorization.Authorizer.Authorize(context.Background(), loopback); d != authorizer.DecisionAllow {
		t.Errorf("the loopback identity behind a denying decorator: %v", d)
	}
}

func TestPrependedAuthorizerStaysBehindTheDelegatedAlwaysAllows(t *testing.T) {
	o := genericoptions.NewDelegatingAuthorizationOptions() // /healthz, /readyz, /livez; system:masters
	c := genericapiserver.NewRecommendedConfig(serializer.CodecFactory{})
	c.Authorization.Authorizer = fixed(authorizer.DecisionNoOpinion) // what ApplyTo installed
	if err := decorateDelegatedAuthorization(c, o, []AuthorizationDecorator{prepend(fixed(authorizer.DecisionDeny))}); err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]*authorizer.AttributesRecord{
		"an always-allowed path": {User: &user.DefaultInfo{Name: "anyone"}, Verb: "get", Path: "/readyz"},
		"a privileged group":     {User: &user.DefaultInfo{Name: "admin", Groups: []string{user.SystemPrivilegedGroup}}, Verb: "list", ResourceRequest: true, Resource: "bars"},
	} {
		if d, _, _ := c.Authorization.Authorizer.Authorize(context.Background(), a); d != authorizer.DecisionAllow {
			t.Errorf("%s behind a denying decorator: %v, want Allow", name, d)
		}
	}
	if d, _, _ := c.Authorization.Authorizer.Authorize(context.Background(), &authorizer.AttributesRecord{User: &user.DefaultInfo{Name: "alice"}, Verb: "get", ResourceRequest: true, Resource: "bars"}); d != authorizer.DecisionDeny {
		t.Errorf("the decorator decides the rest: %v", d)
	}
	// Without decorators, nothing is wrapped.
	c2 := genericapiserver.NewRecommendedConfig(serializer.CodecFactory{})
	c2.Authorization.Authorizer = fixed(authorizer.DecisionNoOpinion)
	if err := decorateDelegatedAuthorization(c2, o, nil); err != nil {
		t.Fatal(err)
	}
	if c2.Authorization.Authorizer != authorizer.Authorizer(fixed(authorizer.DecisionNoOpinion)) {
		t.Error("no decorator, no change")
	}
}
