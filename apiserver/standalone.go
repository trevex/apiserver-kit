// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/authorization/authorizerfactory"
	authzunion "k8s.io/apiserver/pkg/authorization/union"
	genericapiserver "k8s.io/apiserver/pkg/server"
	genericoptions "k8s.io/apiserver/pkg/server/options"
)

// Standalone makes a server that runs without a Kubernetes API server: it
// authenticates, authorizes and admits requests on its own, reads no
// kubeconfig and no in-cluster configuration, starts no core informers and
// runs no API Priority and Fairness. Each function runs after the
// recommended options were applied (c.SecureServing, c.LoopbackClientConfig
// and the etcd storage are set) and before the server is created; it may add
// post-start hooks and health checks to c, and set c.SecureServing.ClientCA
// (c.Authentication.ApplyClientCert) for client certificates.
type Standalone struct {
	// Authentication returns the request authenticator. Required. Requests it
	// does not authenticate are rejected with 401; it may never return the
	// user system:apiserver or the group system:masters, which are reserved
	// for the server's loopback client.
	Authentication func(c *genericapiserver.RecommendedConfig) (authenticator.Request, error)
	// Authorization returns the authorizer and, optionally, its rule
	// resolver. Required. The loopback client is authorized ahead of it.
	Authorization func(c *genericapiserver.RecommendedConfig) (authorizer.Authorizer, authorizer.RuleResolver, error)
	// Admission returns the admission chain; nil, or a nil chain, admits
	// everything. WithAdmissionPlugin and WithExtraAdmissionInitializers
	// configure the Kubernetes admission options and cannot be combined
	// with a standalone server.
	Admission func(c *genericapiserver.RecommendedConfig) (admission.Interface, error)
}

// WithStandalone makes the server standalone (see Standalone).
func (b *Builder) WithStandalone(s Standalone) *Builder {
	b.standalone = &s

	return b
}

// validate checks s against the rest of the builder.
func (s *Standalone) validate(b *Builder) error {
	switch {
	case s.Authentication == nil:
		return errors.New("standalone server: Standalone.Authentication is required")
	case s.Authorization == nil:
		return errors.New("standalone server: Standalone.Authorization is required")
	case len(b.admissionPlugins) > 0:
		return errors.New("standalone server: WithAdmissionPlugin needs the Kubernetes admission options; use Standalone.Admission")
	case b.extraAdmissionInitializers != nil:
		return errors.New("standalone server: WithExtraAdmissionInitializers needs the Kubernetes admission options; use Standalone.Admission")
	}

	return nil
}

// prepareStandaloneOptions removes from o everything that needs a Kubernetes
// API server. It runs before the flags are added, so their help shows the
// standalone defaults, and before ApplyTo: FeatureOptions.ApplyTo fails
// without a Kubernetes client while APF is on (k8s.io/apiserver 0.37), and
// AdmissionOptions.ApplyTo fails without core informers and clients.
func prepareStandaloneOptions(o *genericoptions.RecommendedOptions) {
	o.Authentication = nil
	o.Authorization = nil
	o.CoreAPI = nil
	o.Admission = nil
	o.Features.EnablePriorityAndFairness = false
}

// apply installs s's authentication, authorization and admission on c.
func (s *Standalone) apply(c *genericapiserver.RecommendedConfig) error {
	authn, err := s.Authentication(c)
	if err != nil {
		return fmt.Errorf("standalone authentication: %w", err)
	}
	if authn == nil {
		return errors.New("standalone authentication: no authenticator")
	}
	// Config.Complete puts the loopback token's authenticator ahead of this
	// one (genericapiserver.AuthorizeClientBearerToken).
	c.Authentication.Authenticator = reservedIdentityGuard{authn}

	authz, rules, err := s.Authorization(c)
	if err != nil {
		return fmt.Errorf("standalone authorization: %w", err)
	}
	if authz == nil {
		return errors.New("standalone authorization: no authorizer")
	}
	// The loopback token authenticates as system:apiserver in system:masters;
	// only it can carry that group (reservedIdentityGuard).
	c.Authorization.Authorizer, err = authzunion.New(
		authzunion.NamedAuthorizer{AuthorizerName: "loopback", Authorizer: authorizerfactory.NewPrivilegedGroups(user.SystemPrivilegedGroup)},
		authzunion.NamedAuthorizer{AuthorizerName: "standalone", Authorizer: authz},
	)
	if err != nil {
		return fmt.Errorf("standalone authorization: %w", err)
	}
	if rules != nil {
		c.RuleResolver = rules
	}

	if s.Admission != nil {
		chain, err := s.Admission(c)
		if err != nil {
			return fmt.Errorf("standalone admission: %w", err)
		}
		c.AdmissionControl = chain
	}

	return nil
}

// reservedIdentityGuard rejects a response of a standalone authenticator that
// claims the loopback client's identity: the user system:apiserver or the
// group system:masters, which the kit authorizes unconditionally.
type reservedIdentityGuard struct{ authenticator.Request }

func (g reservedIdentityGuard) AuthenticateRequest(req *http.Request) (*authenticator.Response, bool, error) {
	resp, ok, err := g.Request.AuthenticateRequest(req)
	if err != nil || !ok {
		return nil, false, err
	}
	if resp.User.GetName() == user.APIServerUser || slices.Contains(resp.User.GetGroups(), user.SystemPrivilegedGroup) {
		return nil, false, fmt.Errorf("the identity %q is reserved for the server's loopback client", resp.User.GetName())
	}

	return resp, true, nil
}
