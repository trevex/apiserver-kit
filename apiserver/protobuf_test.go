// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	coordinationv1 "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	genericapiserver "k8s.io/apiserver/pkg/server"

	"go.opendefense.cloud/kit/apiserver/rest"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// serves is a storage of obj's type.
type serves struct{ obj runtime.Object }

func (s serves) New() runtime.Object { return s.obj.DeepCopyObject() }
func (serves) Destroy()              {}

var _ = Describe("offerProtobufIfSupported", func() {
	offered := func(storage map[string]rest.Storage) []string {
		scheme := runtime.NewScheme()
		Expect(coordinationv1.AddToScheme(scheme)).To(Succeed())
		scheme.AddKnownTypes(coordinationv1.SchemeGroupVersion, &statusObj{})
		info := genericapiserver.NewDefaultAPIGroupInfo(coordinationv1.GroupName, scheme, metav1.ParameterCodec, serializer.NewCodecFactory(scheme))
		info.VersionedResourcesStorageMap["v1"] = storage
		Expect(offerProtobufIfSupported(scheme, map[string]*genericapiserver.APIGroupInfo{coordinationv1.GroupName: &info})).To(Succeed())

		var types []string
		for _, i := range info.NegotiatedSerializer.SupportedMediaTypes() {
			types = append(types, i.MediaType)
		}

		return types
	}

	It("leaves it to a group whose types have a protobuf encoding", func() {
		Expect(offered(map[string]rest.Storage{"leases": serves{&coordinationv1.Lease{}}})).
			To(ContainElements(runtime.ContentTypeJSON, runtime.ContentTypeProtobuf))
	})

	It("takes it from a group with one type that has none", func() {
		Expect(offered(map[string]rest.Storage{"leases": serves{&coordinationv1.Lease{}}, "statusobjs": serves{&statusObj{}}})).
			To(And(ContainElements(runtime.ContentTypeJSON, runtime.ContentTypeYAML), Not(ContainElement(runtime.ContentTypeProtobuf))))
	})
})
