// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest

import (
	"reflect"
	"slices"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// SkipReadinessKinds names kinds of the client's scheme that the server
// does not serve (a server that serves only part of a group, say):
// WaitUntilReadyWithTimeout, which waits for every kind of the scheme in
// the server's groups, leaves them (and their lists) out.
func (e *Environment) SkipReadinessKinds(gvks ...schema.GroupVersionKind) {
	e.skipReadiness = append(e.skipReadiness, gvks...)
}

// readinessScheme is s without the skipped kinds and their lists; s itself
// when none is skipped.
func readinessScheme(s *runtime.Scheme, skip []schema.GroupVersionKind) *runtime.Scheme {
	if len(skip) == 0 {
		return s
	}
	skipped := func(gvk schema.GroupVersionKind) bool {
		return slices.ContainsFunc(skip, func(k schema.GroupVersionKind) bool {
			return k.GroupVersion() == gvk.GroupVersion() && (gvk.Kind == k.Kind || gvk.Kind == k.Kind+"List")
		})
	}
	r := runtime.NewScheme()
	for gvk, typ := range s.AllKnownTypes() {
		if skipped(gvk) {
			continue
		}
		obj, ok := reflect.TypeAssert[runtime.Object](reflect.New(typ))
		if !ok {
			continue
		}
		if unversioned, _ := s.IsUnversioned(obj); unversioned {
			r.AddUnversionedTypes(gvk.GroupVersion(), obj)

			continue
		}
		r.AddKnownTypeWithName(gvk, obj)
	}

	return r
}
