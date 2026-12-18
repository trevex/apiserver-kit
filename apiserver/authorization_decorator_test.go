// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"context"
	"errors"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapiserver "k8s.io/apiserver/pkg/server"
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
