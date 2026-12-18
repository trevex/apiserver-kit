// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"errors"

	genericapiserver "k8s.io/apiserver/pkg/server"

	"go.opendefense.cloud/kit/apiserver/rest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type wrapped struct {
	rest.Storage
	path string
}

var _ = Describe("decorateStorage", func() {
	It("wraps each path of each group once and shares the result across versions", func() {
		bars, status := &mockStorage{name: "bars"}, &mockStorage{name: "bars/status"}
		shared := map[string]rest.Storage{"bars": bars, "bars/status": status}
		groups := map[string]*genericapiserver.APIGroupInfo{"foo.example.com": {
			VersionedResourcesStorageMap: map[string]map[string]rest.Storage{"v1": shared, "v1beta1": {"bars": bars, "bars/status": status}},
		}}
		calls := 0
		Expect(decorateStorage(groups, []StorageDecorator{func(group, path string, s rest.Storage) (rest.Storage, error) {
			calls++
			Expect(group).To(Equal("foo.example.com"))

			return &wrapped{Storage: s, path: path}, nil
		}})).To(Succeed())
		Expect(calls).To(Equal(2), "once per path, not per version")
		v1 := groups["foo.example.com"].VersionedResourcesStorageMap["v1"]
		v1beta1 := groups["foo.example.com"].VersionedResourcesStorageMap["v1beta1"]
		Expect(v1["bars"]).To(BeIdenticalTo(v1beta1["bars"]))
		Expect(v1["bars/status"].(*wrapped).path).To(Equal("bars/status"))
	})

	It("decorates a storage map that versions share once, as Builder installs it", func() {
		bars, status := &mockStorage{name: "bars"}, &mockStorage{name: "bars/status"}
		shared := map[string]rest.Storage{"bars": bars, "bars/status": status}
		groups := map[string]*genericapiserver.APIGroupInfo{"g": {
			VersionedResourcesStorageMap: map[string]map[string]rest.Storage{"v1": shared, "v1beta1": shared, "v1alpha1": shared},
		}}
		calls := 0
		Expect(decorateStorage(groups, []StorageDecorator{func(_, path string, s rest.Storage) (rest.Storage, error) {
			calls++
			Expect(s).NotTo(BeAssignableToTypeOf(&wrapped{}), "%s decorated twice", path)

			return &wrapped{Storage: s, path: path}, nil
		}})).To(Succeed())
		Expect(calls).To(Equal(2), "once per store")
		for _, v := range []string{"v1", "v1beta1", "v1alpha1"} {
			got := groups["g"].VersionedResourcesStorageMap[v]
			Expect(got["bars"].(*wrapped).Storage).To(BeIdenticalTo(bars), v)
			Expect(got["bars/status"].(*wrapped).Storage).To(BeIdenticalTo(status), v)
		}
	})

	It("decorates each version's own store when versions do not share one", func() {
		v1Bars, v2Bars := &mockStorage{name: "bars"}, &mockStorage{name: "bars"}
		groups := map[string]*genericapiserver.APIGroupInfo{"g": {
			VersionedResourcesStorageMap: map[string]map[string]rest.Storage{"v1": {"bars": v1Bars}, "v2": {"bars": v2Bars}},
		}}
		calls := 0
		Expect(decorateStorage(groups, []StorageDecorator{func(_, path string, s rest.Storage) (rest.Storage, error) {
			calls++

			return &wrapped{Storage: s, path: path}, nil
		}})).To(Succeed())
		Expect(calls).To(Equal(2), "once per store")
		v1 := groups["g"].VersionedResourcesStorageMap["v1"]["bars"].(*wrapped)
		v2 := groups["g"].VersionedResourcesStorageMap["v2"]["bars"].(*wrapped)
		Expect(v1.Storage).To(BeIdenticalTo(v1Bars))
		Expect(v2.Storage).To(BeIdenticalTo(v2Bars))
	})

	It("applies decorators in order and stops at the first error", func() {
		groups := map[string]*genericapiserver.APIGroupInfo{"g": {
			VersionedResourcesStorageMap: map[string]map[string]rest.Storage{"v1": {"bars": &mockStorage{name: "bars"}}},
		}}
		err := decorateStorage(groups, []StorageDecorator{
			func(_, _ string, s rest.Storage) (rest.Storage, error) {
				return &wrapped{Storage: s, path: "first"}, nil
			},
			func(_, _ string, s rest.Storage) (rest.Storage, error) {
				Expect(s.(*wrapped).path).To(Equal("first"))

				return nil, errors.New("boom")
			},
		})
		Expect(err).To(MatchError(ContainSubstring(`decorating g "bars": boom`)))
	})

	It("is a no-op without decorators", func() {
		bars := &mockStorage{name: "bars"}
		groups := map[string]*genericapiserver.APIGroupInfo{"g": {
			VersionedResourcesStorageMap: map[string]map[string]rest.Storage{"v1": {"bars": bars}},
		}}
		Expect(decorateStorage(groups, nil)).To(Succeed())
		Expect(groups["g"].VersionedResourcesStorageMap["v1"]["bars"]).To(BeIdenticalTo(bars))
	})
})
