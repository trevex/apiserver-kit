// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestReadinessSchemeLeavesOutSkippedKinds(t *testing.T) {
	s := runtime.NewScheme()
	if err := corev1.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	gv := corev1.SchemeGroupVersion
	r := readinessScheme(s, []schema.GroupVersionKind{gv.WithKind("Secret")})
	known := r.KnownTypes(gv)
	for _, kind := range []string{"Secret", "SecretList"} {
		if _, ok := known[kind]; ok {
			t.Errorf("%s is skipped, but known", kind)
		}
	}
	for _, kind := range []string{"ConfigMap", "ConfigMapList", "Pod"} {
		if _, ok := known[kind]; !ok {
			t.Errorf("%s is not skipped, but unknown", kind)
		}
	}
	if _, ok := s.KnownTypes(gv)["Secret"]; !ok {
		t.Error("the original scheme is unchanged")
	}
	if readinessScheme(s, nil) != s {
		t.Error("without skipped kinds, the scheme itself")
	}
}
