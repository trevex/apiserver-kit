// Copyright BWI GmbH and apiserver-kit contributors
// SPDX-License-Identifier: Apache-2.0

package envtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

// kubeAPIServerVersion is the output of envtest's kube-apiserver --version,
// found the way envtest finds it, or "" if it cannot be run.
func kubeAPIServerVersion(env *envtest.Environment) string {
	bin := env.ControlPlane.GetAPIServer().Path
	if bin == "" {
		bin = os.Getenv("TEST_ASSET_KUBE_APISERVER")
	}
	if bin == "" {
		dir := env.BinaryAssetsDirectory
		if dir == "" {
			dir = os.Getenv("KUBEBUILDER_ASSETS")
		}
		if dir == "" {
			dir = "/usr/local/kubebuilder/bin"
		}
		bin = filepath.Join(dir, "kube-apiserver")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output() //nolint:gosec // envtest's own kube-apiserver binary
	if err != nil {
		return ""
	}

	return string(out)
}

var kubeVersion = regexp.MustCompile(`v(\d+)\.(\d+)\.`)

// supportsUIDHeaders reports whether a kube-apiserver of version (its
// --version output) forwards the user's UID to aggregated servers: 1.33
// and later, where RemoteRequestHeaderUID is on by default (1.32 has the
// --requestheader-uid-headers flag, but forwards no UID without the
// feature gate). An unknown version counts as a current one.
func supportsUIDHeaders(version string) bool {
	m := kubeVersion.FindStringSubmatch(version)
	if m == nil {
		return true
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])

	return major > 1 || minor >= 33
}
