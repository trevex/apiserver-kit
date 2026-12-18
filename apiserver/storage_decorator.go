// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"fmt"
	"reflect"

	genericapiserver "k8s.io/apiserver/pkg/server"

	"go.opendefense.cloud/kit/apiserver/rest"
)

// StorageDecorator wraps the storage of one resource path of an API group,
// such as "bars" or "bars/status", before the group is installed, and returns
// what is installed instead (s itself to leave the path unchanged). The
// installer discovers what a path supports (get, list, watch, patch, short
// names, ...) by type assertion, so a wrapper should embed the concrete store
// (rest.Unwrap) and override only what it changes.
type StorageDecorator func(group, path string, s rest.Storage) (rest.Storage, error)

// WithStorageDecorator adds a decorator; decorators run in the order added.
func (b *Builder) WithStorageDecorator(d StorageDecorator) *Builder {
	if d != nil {
		b.storageDecorators = append(b.storageDecorators, d)
	}

	return b
}

// decorateStorage applies decorators to every path of every group, once per
// store: versions of a group that share a path's store share its decorated
// storage, and a version with a store of its own gets a decoration of its own.
// Versions may share one storage map (Builder does): a map is decorated once,
// so a store it already holds decorated is not decorated again.
func decorateStorage(groups map[string]*genericapiserver.APIGroupInfo, decorators []StorageDecorator) error {
	if len(decorators) == 0 {
		return nil
	}
	type key struct {
		path  string
		store rest.Storage
	}
	for group, info := range groups {
		done := map[key]rest.Storage{}
		seen := map[uintptr]bool{} // storage maps, by identity
		for _, storage := range info.VersionedResourcesStorageMap {
			m := reflect.ValueOf(storage).Pointer()
			if seen[m] {
				continue
			}
			seen[m] = true
			for path, s := range storage {
				// Stores are pointers; a store of a type that cannot be a
				// map key is decorated per version.
				shareable := reflect.TypeOf(s) != nil && reflect.TypeOf(s).Comparable()
				k := key{path: path, store: s}
				if shareable {
					if d, ok := done[k]; ok {
						storage[path] = d

						continue
					}
				}
				d := s
				for _, decorate := range decorators {
					var err error
					if d, err = decorate(group, path, d); err != nil {
						return fmt.Errorf("decorating %s %q: %w", group, path, err)
					}
				}
				if shareable {
					done[k] = d
				}
				storage[path] = d
			}
		}
	}

	return nil
}
