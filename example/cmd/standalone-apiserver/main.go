// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

// Command standalone-apiserver is the example's Bar API served standalone:
// static bearer tokens, a small policy, one admission rule, and no
// Kubernetes API server.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/pflag"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/authenticatorfactory"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapiserver "k8s.io/apiserver/pkg/server"
	"k8s.io/apiserver/pkg/server/healthz"

	"go.opendefense.cloud/kit/apiserver"
	"go.opendefense.cloud/kit/example/api/foo"
	"go.opendefense.cloud/kit/example/api/foo/install"
	"go.opendefense.cloud/kit/example/api/foo/v1alpha1"
	"go.opendefense.cloud/kit/example/client-go/clientset/versioned"
	"go.opendefense.cloud/kit/example/client-go/openapi"
)

var scheme = runtime.NewScheme()

func init() {
	install.Install(scheme)
	metav1.AddToGroupVersion(scheme, schema.GroupVersion{Version: "v1"})
	unversioned := schema.GroupVersion{Group: "", Version: "v1"}
	scheme.AddUnversionedTypes(unversioned, &metav1.Status{}, &metav1.APIVersions{}, &metav1.APIGroupList{}, &metav1.APIGroup{}, &metav1.APIResourceList{})
}

func main() {
	var tokens map[string]string
	code := apiserver.NewBuilder(scheme).
		WithComponentName("standalone").
		WithOpenAPIDefinitions("standalone", "v0.1.0", openapi.GetOpenAPIDefinitions).
		With(apiserver.Resource(&foo.Bar{}, v1alpha1.SchemeGroupVersion)).
		WithFlags(func(fs *pflag.FlagSet) {
			fs.StringToStringVar(&tokens, "token", nil, "TOKEN=USER/GROUP: a bearer token and the identity it authenticates as (repeatable)")
		}).
		WithStandalone(apiserver.Standalone{
			Authentication: func(*genericapiserver.RecommendedConfig) (authenticator.Request, error) {
				users := map[string]*user.DefaultInfo{}
				for token, id := range tokens {
					name, group, _ := strings.Cut(id, "/")
					users[token] = &user.DefaultInfo{Name: name, Groups: []string{group, user.AllAuthenticated}}
				}

				return authenticatorfactory.NewFromTokens(users, nil), nil
			},
			Authorization: func(c *genericapiserver.RecommendedConfig) (authorizer.Authorizer, authorizer.RuleResolver, error) {
				listed := &atomic.Bool{}
				c.AddReadyzChecks(healthz.NamedCheck("loopback", func(*http.Request) error {
					if !listed.Load() {
						return errors.New("the loopback client has not listed bars yet")
					}

					return nil
				}))
				err := c.AddPostStartHook("loopback-list", func(hc genericapiserver.PostStartHookContext) error {
					cs, err := versioned.NewForConfig(hc.LoopbackClientConfig)
					if err != nil {
						return err
					}
					go wait.UntilWithContext(hc, func(ctx context.Context) {
						if _, err := cs.FooV1alpha1().Bars("").List(ctx, metav1.ListOptions{}); err == nil {
							listed.Store(true)
						}
					}, time.Second)

					return nil
				})

				return authorizer.AuthorizerFunc(authorize), nil, err
			},
			Admission: func(*genericapiserver.RecommendedConfig) (admission.Interface, error) { return denyForbidden{}, nil },
		}).
		Execute()
	os.Exit(code)
}

// authorize: foo:editors may do everything; foo:viewers may get bars, and
// list or watch them only with the label selector team=a.
func authorize(_ context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	groups := a.GetUser().GetGroups()
	switch {
	case slices.Contains(groups, "foo:editors"):
		return authorizer.DecisionAllow, "", nil
	case slices.Contains(groups, "foo:viewers") && a.IsResourceRequest() && a.GetResource() == "bars":
		switch a.GetVerb() {
		case "get":
			return authorizer.DecisionAllow, "", nil
		case "list", "watch":
			reqs, err := a.GetLabelSelector()
			if err == nil && len(reqs) == 1 && reqs[0].Key() == "team" &&
				(reqs[0].Operator() == selection.Equals || reqs[0].Operator() == selection.DoubleEquals) && reqs[0].Values().Has("a") {
				return authorizer.DecisionAllow, "", nil
			}

			return authorizer.DecisionDeny, "list and watch need the label selector team=a", nil
		}
	}

	return authorizer.DecisionNoOpinion, "", nil
}

// denyForbidden rejects a Bar named "forbidden".
type denyForbidden struct{}

func (denyForbidden) Handles(o admission.Operation) bool { return o == admission.Create }

func (denyForbidden) Validate(_ context.Context, a admission.Attributes, _ admission.ObjectInterfaces) error {
	if a.GetName() == "forbidden" {
		return admission.NewForbidden(a, errors.New("the name forbidden is forbidden"))
	}

	return nil
}
