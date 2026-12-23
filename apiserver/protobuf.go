// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package apiserver

import (
	"slices"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	genericapiserver "k8s.io/apiserver/pkg/server"
)

// offerProtobufIfSupported stops every group from offering protobuf that has a
// type which cannot be encoded as protobuf. A client that prefers protobuf and
// also accepts JSON, as those of kube-controller-manager do, gets JSON then;
// otherwise each of its requests ends in a 406, and a deleted namespace, whose
// content that client lists, stays Terminating.
//
// A group has one serializer for all its resources, so one such type is enough.
func offerProtobufIfSupported(scheme *runtime.Scheme, groups map[string]*genericapiserver.APIGroupInfo) error {
	for group, info := range groups {
		supported, err := protobufSupported(scheme, group, info)
		if err != nil {
			return err
		}
		if !supported {
			info.NegotiatedSerializer = withoutProtobuf{info.NegotiatedSerializer}
		}
	}

	return nil
}

// protobufSupported reports whether every type that info serves, in the
// version it serves it in, can be encoded as protobuf.
func protobufSupported(scheme *runtime.Scheme, group string, info *genericapiserver.APIGroupInfo) (bool, error) {
	for version, storage := range info.VersionedResourcesStorageMap {
		gv := schema.GroupVersion{Group: group, Version: version}
		for _, s := range storage {
			obj := s.New()
			kinds, _, err := scheme.ObjectKinds(obj)
			if err != nil {
				return false, err
			}
			// A subresource may serve a type of another group.
			if gvk := gv.WithKind(kinds[0].Kind); scheme.Recognizes(gvk) {
				if obj, err = scheme.New(gvk); err != nil {
					return false, err
				}
			}
			if !marshalsProtobuf(obj) {
				return false, nil
			}
		}
	}

	return true, nil
}

// marshalsProtobuf reports whether the protobuf serializer can encode obj.
func marshalsProtobuf(obj runtime.Object) bool {
	switch obj.(type) {
	case runtime.ProtobufMarshaller, runtime.ProtobufReverseMarshaller, interface{ Marshal() ([]byte, error) }:
		return true
	}

	return false
}

// withoutProtobuf is a serializer that does not offer protobuf.
type withoutProtobuf struct{ runtime.NegotiatedSerializer }

func (s withoutProtobuf) SupportedMediaTypes() []runtime.SerializerInfo {
	return slices.DeleteFunc(slices.Clone(s.NegotiatedSerializer.SupportedMediaTypes()), func(i runtime.SerializerInfo) bool {
		return i.MediaType == runtime.ContentTypeProtobuf
	})
}
