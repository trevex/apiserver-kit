// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"fmt"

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
// path: a path's storage is shared by all versions of its group.
func decorateStorage(groups map[string]*genericapiserver.APIGroupInfo, decorators []StorageDecorator) error {
	if len(decorators) == 0 {
		return nil
	}
	for group, info := range groups {
		done := map[string]rest.Storage{}
		for _, storage := range info.VersionedResourcesStorageMap {
			for path, s := range storage {
				if d, ok := done[path]; ok {
					storage[path] = d

					continue
				}
				for _, decorate := range decorators {
					var err error
					if s, err = decorate(group, path, s); err != nil {
						return fmt.Errorf("decorating %s %q: %w", group, path, err)
					}
				}
				done[path] = s
				storage[path] = s
			}
		}
	}

	return nil
}
