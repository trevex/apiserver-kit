// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"errors"
	"fmt"

	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/authorization/authorizerfactory"
	"k8s.io/apiserver/pkg/authorization/path"
	"k8s.io/apiserver/pkg/authorization/union"
	genericapiserver "k8s.io/apiserver/pkg/server"
	genericoptions "k8s.io/apiserver/pkg/server/options"
)

// AuthorizationDecorator wraps the server's authorizer once the options were
// applied: the delegated authorizer of an aggregated server, or a standalone
// server's own. It returns what is installed instead; to put an authorizer
// ahead of the existing one, return a union of both. It may add readyz
// checks and post-start hooks to c. The rule resolver is not changed.
//
// Whatever it returns stays behind the server's guards, which decide first:
// a standalone server's loopback identity and its refusal to let anyone
// impersonate it; an aggregated server's always-allowed paths and groups
// (--authorization-always-allow-paths, system:masters by default).
type AuthorizationDecorator func(c *genericapiserver.RecommendedConfig, a authorizer.Authorizer) (authorizer.Authorizer, error)

// WithAuthorizationDecorator adds a decorator; decorators run in the order added.
func (b *Builder) WithAuthorizationDecorator(d AuthorizationDecorator) *Builder {
	if d != nil {
		b.authorizationDecorators = append(b.authorizationDecorators, d)
	}

	return b
}

// decorateAuthorization replaces c's authorizer by each decorator's result.
func decorateAuthorization(c *genericapiserver.RecommendedConfig, decorators []AuthorizationDecorator) error {
	for i, d := range decorators {
		a, err := d(c, c.Authorization.Authorizer)
		if err != nil {
			return fmt.Errorf("authorization decorator %d: %w", i, err)
		}
		if a == nil {
			return errors.New("an authorization decorator returned no authorizer")
		}
		c.Authorization.Authorizer = a
	}

	return nil
}

// decorateDelegatedAuthorization decorates an aggregated server's authorizer
// and puts o's always-allowed groups and paths ahead of the result again,
// as the delegated authorizer has them ahead of its webhook. Without
// decorators (or without delegated authorization), nothing changes.
func decorateDelegatedAuthorization(c *genericapiserver.RecommendedConfig, o *genericoptions.DelegatingAuthorizationOptions, decorators []AuthorizationDecorator) error {
	if len(decorators) == 0 {
		return nil
	}
	if err := decorateAuthorization(c, decorators); err != nil {
		return err
	}
	if o == nil {
		return nil
	}
	var guards []union.NamedAuthorizer
	if len(o.AlwaysAllowGroups) > 0 {
		guards = append(guards, union.NamedAuthorizer{AuthorizerName: "kubernetes.io/always-allow-groups", Authorizer: authorizerfactory.NewPrivilegedGroups(o.AlwaysAllowGroups...)})
	}
	if len(o.AlwaysAllowPaths) > 0 {
		a, err := path.NewAuthorizer(o.AlwaysAllowPaths)
		if err != nil {
			return fmt.Errorf("authorization always-allow paths: %w", err)
		}
		guards = append(guards, union.NamedAuthorizer{AuthorizerName: "kubernetes.io/always-allow-paths", Authorizer: a})
	}
	if len(guards) == 0 {
		return nil
	}
	a, err := union.New(append(guards, union.NamedAuthorizer{AuthorizerName: "decorated", Authorizer: c.Authorization.Authorizer})...)
	if err != nil {
		return fmt.Errorf("authorization decorators: %w", err)
	}
	c.Authorization.Authorizer = a

	return nil
}
