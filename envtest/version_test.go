// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest

import "testing"

func TestSupportsUIDHeaders(t *testing.T) {
	for out, want := range map[string]bool{
		"Kubernetes v1.33.0\n":     true,
		"Kubernetes v1.32.4":       false, // forwards no UID by default (RemoteRequestHeaderUID is off)
		"Kubernetes v1.31.2\n":     false,
		"Kubernetes v1.28.0":       false,
		"Kubernetes v2.0.0":        true,
		"Kubernetes v1.34.0-alpha": true,
		"something else":           true, // unknown: assume a current kube-apiserver
	} {
		if got := supportsUIDHeaders(out); got != want {
			t.Errorf("%q: %v, want %v", out, got, want)
		}
	}
}
