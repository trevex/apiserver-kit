// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"

	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/authorization/union"
	"k8s.io/apiserver/pkg/endpoints/request"
	genericapiserver "k8s.io/apiserver/pkg/server"
)

// deniedUser is denied every request by the example's decorator.
const deniedUser = "example:denied"

// whoamiPaths answer with the user the server authenticated: /whoami
// directly, and the group path through kube-apiserver's aggregator.
var whoamiPaths = map[string]bool{
	"/whoami": true,
	"/apis/foo.opendefense.cloud/v1alpha1/whoami": true,
}

// withWhoami serves /whoami behind the handler chain (so authenticated and
// authorized) and lets any authenticated user GET it, ahead of the
// delegated authorizer: the example of WithAuthorizationDecorator. The
// response carries the process's FOO variable in X-Example-Foo, for the
// kit's envtest replica spec.
func withWhoami(c *genericapiserver.RecommendedConfig, delegated authorizer.Authorizer) (authorizer.Authorizer, error) {
	chain := c.BuildHandlerChainFunc
	c.BuildHandlerChainFunc = func(h http.Handler, conf *genericapiserver.Config) http.Handler {
		return chain(whoamiHandler(h), conf)
	}

	return union.New(
		union.NamedAuthorizer{AuthorizerName: "whoami", Authorizer: authorizer.AuthorizerFunc(authorizeWhoami)},
		union.NamedAuthorizer{AuthorizerName: "delegated", Authorizer: delegated},
	)
}

func authorizeWhoami(_ context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
	// The user example:denied is denied everything: the kit's envtest checks
	// that the always-allowed groups and paths still decide ahead of it.
	if u := a.GetUser(); u != nil && u.GetName() == deniedUser {
		return authorizer.DecisionDeny, "example:denied is denied by the decorator", nil
	}
	if a.IsResourceRequest() || a.GetPath() != "/whoami" || a.GetVerb() != "get" {
		return authorizer.DecisionNoOpinion, "", nil
	}
	if u := a.GetUser(); u == nil || u.GetName() == "" || u.GetName() == user.Anonymous {
		return authorizer.DecisionNoOpinion, "", nil
	}

	return authorizer.DecisionAllow, "any authenticated user may ask who it is", nil
}

func whoamiHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !whoamiPaths[r.URL.Path] || r.Method != http.MethodGet {
			next.ServeHTTP(w, r)

			return
		}
		u, ok := request.UserFrom(r.Context())
		if !ok {
			http.Error(w, "no user", http.StatusUnauthorized)

			return
		}
		info := authenticationv1.UserInfo{Username: u.GetName(), UID: u.GetUID(), Groups: u.GetGroups()}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Example-Foo", os.Getenv("FOO"))
		_ = json.NewEncoder(w).Encode(info)
	})
}
