// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"errors"
	"fmt"

	"k8s.io/apiserver/pkg/authorization/authorizer"
	genericapiserver "k8s.io/apiserver/pkg/server"
)

// AuthorizationDecorator wraps the server's authorizer once the options were
// applied: the delegated authorizer of an aggregated server, or a standalone
// server's own (behind its loopback and impersonation guards). It returns
// what is installed instead; to put an authorizer ahead of the existing one,
// return a union of both. It may add readyz checks and post-start hooks to
// c. The rule resolver is not changed.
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
