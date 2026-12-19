# apiserver-kit

[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/opendefensecloud/apiserver-kit/badge)](https://scorecard.dev/viewer/?uri=github.com/opendefensecloud/apiserver-kit)

A Go library for building Kubernetes-style aggregated API servers with minimal boilerplate.

## Overview

This library provides:

- **Builder pattern** for constructing API servers with etcd storage, TLS, admission, and OpenAPI support
- **Generic resource registration** that automatically configures storage and status subresources
- **Strategy interfaces** for customizing validation, normalization, and update semantics
- **Test environment** wrapper for integration testing with aggregated API servers

## Installation

```bash
go get go.opendefense.cloud/kit
```

## Quick Start

### 1. Define your resource type

Your resource must implement `resource.Object`:

```go
package v1alpha1

import (
    metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
    "k8s.io/apimachinery/pkg/runtime"
    "k8s.io/apimachinery/pkg/runtime/schema"
)

type MyResource struct {
    metav1.TypeMeta   `json:",inline"`
    metav1.ObjectMeta `json:"metadata,omitempty"`
    Spec              MyResourceSpec   `json:"spec,omitempty"`
    Status            MyResourceStatus `json:"status,omitempty"`
}

// Required: resource.Object interface
func (m *MyResource) GetObjectMeta() *metav1.ObjectMeta { return &m.ObjectMeta }
func (m *MyResource) NamespaceScoped() bool             { return true }
func (m *MyResource) New() runtime.Object               { return &MyResource{} }
func (m *MyResource) NewList() runtime.Object           { return &MyResourceList{} }
func (m *MyResource) GetGroupResource() schema.GroupResource {
    return schema.GroupResource{Group: "mygroup.example.com", Resource: "myresources"}
}

// Optional: enable /status subresource
func (m *MyResource) CopyStatusTo(obj runtime.Object) {
    obj.(*MyResource).Status = m.Status
}

// Optional: set singularName for kubectl usage
func (m *MyResource) GetSingularName() string {
    return "myresource"
}

// Optional: set shortNames for kubectl usage
func (m *MyResource) ShortNames() []string {
    return []string{"mr", "mrs"}
}
```

### 2. Build and run the API server

```go
package main

import (
    "os"

    "go.opendefense.cloud/kit/apiserver"
    "k8s.io/apimachinery/pkg/runtime"

    myv1alpha1 "example.com/myproject/api/v1alpha1"
)

func main() {
    scheme := runtime.NewScheme()
    myv1alpha1.AddToScheme(scheme)

    os.Exit(apiserver.NewBuilder(scheme).
        WithComponentName("myapi").
        WithGroupVersions(myv1alpha1.SchemeGroupVersion).
        With(apiserver.Resource[*myv1alpha1.MyResource](&myv1alpha1.MyResource{}, myv1alpha1.SchemeGroupVersion)).
        WithOpenAPIDefinitions("My API", "v1alpha1", myv1alpha1.GetOpenAPIDefinitions).
        Execute())
}
```

### 3. Integration testing with envtest

```go
package myresource_test

import (
    "testing"
    "time"

    . "github.com/onsi/ginkgo/v2"
    . "github.com/onsi/gomega"

    "go.opendefense.cloud/kit/envtest"
)

var testEnv *envtest.Environment

func TestMyResource(t *testing.T) {
    RegisterFailHandler(Fail)
    RunSpecs(t, "MyResource Suite")
}

var _ = BeforeSuite(func() {
    var err error
    testEnv, err = envtest.NewEnvironment(
        "path/to/cmd/apiserver",           // main.go path
        []string{"path/to/crds"},          // CRD directories
        []string{"path/to/apiservices"},   // APIService directories
    )
    Expect(err).NotTo(HaveOccurred())

    _, err = testEnv.Start(scheme, GinkgoWriter)
    Expect(err).NotTo(HaveOccurred())

    err = testEnv.WaitUntilReadyWithTimeout(30 * time.Second)
    Expect(err).NotTo(HaveOccurred())
})

var _ = AfterSuite(func() {
    Expect(testEnv.Stop()).To(Succeed())
})
```

`WaitUntilReadyWithTimeout` waits until every kind of the scheme in the
server's groups is discoverable. A server that serves only part of a group
names the kinds it leaves out with `SkipReadinessKinds` before waiting.
`StartReplica` starts another process of the server on the same etcd;
`Stop` stops the replicas still running.

## Customizing Resource Behavior

Resources can implement optional interfaces to customize API server behavior:

| Interface                   | Purpose                               |
| ---                         | ---                                   |
| `Validater`                 | Validate on create                    |
| `ValidateUpdater`           | Validate on update                    |
| `NameValidator`             | Override metadata.name rules          |
| `PrepareForCreater`         | Normalize before create               |
| `PrepareForUpdater`         | Normalize before update               |
| `Canonicalizer`             | Transform to canonical form           |
| `AllowCreateOnUpdater`      | Allow PUT to create                   |
| `AllowUnconditionalUpdater` | Allow updates without resourceVersion |
| `TableConverter`            | Custom kubectl table output           |
| `ShortNamesProvider`        | Custom short names for the resource   |
| `SingularNameProvider`      | Define the singular name              |

Example validation:

```go
func (m *MyResource) Validate(ctx context.Context) field.ErrorList {
    var errs field.ErrorList
    if m.Spec.Name == "" {
        errs = append(errs, field.Required(field.NewPath("spec", "name"), "name is required"))
    }
    return errs
}
```

### Object name validation

On create, `DefaultStrategy` validates `metadata.name` as a DNS-1123
subdomain. Resources can override the rules by implementing `NameValidator`
(the signature matches apimachinery's `ValidateNameFunc`).

Example override to use the stricter DNS1123 Label Rules:

```go
func (m *MyResource) ValidateName(name string, prefix bool) []string {
    return apimachineryvalidation.NameIsDNSLabel(name, prefix)
}
```

`prefix` is `true` when validating `metadata.generateName`  and `false` when
validating the final `metadata.name`. Use an apimachinery `NameIsDNS*` helper
rather than `validation.IsDNS*` so the prefix case is handled correctly.

## Standalone servers

By default the kit builds an aggregated API server: it delegates
authentication and authorization to a Kubernetes API server, reads a
kubeconfig or the in-cluster configuration, starts core informers, and runs
the Kubernetes admission chain and API Priority and Fairness. `WithStandalone`
builds a server that needs none of that, only etcd:

```go
apiserver.NewBuilder(scheme).
    With(apiserver.Resource(&foo.Bar{}, v1alpha1.SchemeGroupVersion)).
    WithStandalone(apiserver.Standalone{
        Authentication: func(c *genericapiserver.RecommendedConfig) (authenticator.Request, error) { ... },
        Authorization:  func(c *genericapiserver.RecommendedConfig) (authorizer.Authorizer, authorizer.RuleResolver, error) { ... },
        Admission:      func(c *genericapiserver.RecommendedConfig) (admission.Interface, error) { ... }, // optional
    }).
    Execute()
```

`WithStandalone` removes the delegated authentication and authorization
options, the core API options (`--kubeconfig`), the Kubernetes admission
options and API Priority and Fairness before the flags are added, so none of
their flags exist. The caller supplies:

- `Authentication` (required): the request authenticator. Unauthenticated
  requests get 401.
- `Authorization` (required): the authorizer and, optionally, its rule
  resolver. It sees the request's label and field selectors.
- `Admission` (optional): the admission chain. `WithAdmissionPlugin` and
  `WithExtraAdmissionInitializers` configure the Kubernetes admission options
  and are rejected on a standalone server.

Each function runs after the recommended options are applied, so
`c.LoopbackClientConfig`, `c.SecureServing` and storage are set. It may add
post-start hooks and health checks to `c`.

The server's loopback client authenticates as the user `system:apiserver` in
the group `system:masters`, and the kit authorizes that group ahead of the
caller's authorizer. That identity is reserved: a response from the caller's
authenticator that names the user `system:apiserver` or the group
`system:masters` is rejected with 401, and impersonating either one is denied
with 403 whatever the caller's authorizer says. Other impersonation (the
verbs `impersonate` and `impersonate:<mode>`) is the caller's authorizer's
decision; deny those verbs there if the server has no use for them.

[`example/cmd/standalone-apiserver`](example/cmd/standalone-apiserver) is a
small standalone server with static tokens, a selector-aware authorizer and
one admission rule. Its startup test runs it on etcd alone.

### Storage decorators

`WithStorageDecorator` wraps the storage of each resource path (for example
`bars` or `bars/status`) before the API group is installed, on any server.
Decorators run in the order they are added, once per store: versions that
share a path's store share its decorated storage. The installer
discovers what a path supports (get, list, watch, patch, ...) by type
assertion, so a wrapper should embed the concrete store and override only
the methods it changes.

```go
b.WithStorageDecorator(func(group, path string, s rest.Storage) (rest.Storage, error) {
    if path != "bars" {
        return s, nil
    }
    return &filteredBars{Store: rest.Unwrap(s)}, nil
})
```

### Decorating the authorizer

`WithAuthorizationDecorator` replaces the server's authorizer once the
options are applied: the delegated authorizer of an aggregated server, or a
standalone server's own. Decorators run in the order they are added, each on
the previous one's result. To put an authorizer ahead of the existing one,
return a union:

```go
b.WithAuthorizationDecorator(func(c *genericapiserver.RecommendedConfig, a authorizer.Authorizer) (authorizer.Authorizer, error) {
    return union.New(
        union.NamedAuthorizer{AuthorizerName: "mine", Authorizer: mine},
        union.NamedAuthorizer{AuthorizerName: "delegated", Authorizer: a},
    )
})
```

Whatever the decorators return stays behind the server's guards, which
decide first: a standalone server's loopback identity (`system:masters`) and
its refusal to let anyone impersonate it; an aggregated server's
always-allowed groups and paths (`system:masters`, `/healthz`, `/readyz`,
`/livez` by default, or `--authorization-always-allow-paths`). A decorator
therefore cannot deny those. For every other request an authorizer it puts
ahead decides first, in both modes: it must return `NoOpinion` for every
request it does not target, or it replaces the delegated authorizer (of an
aggregated server) or the standalone server's own authorizer for those
requests. An `Allow` or `Deny` is final; the authorizer behind it is never
asked.

A decorator may also add readyz checks and post-start hooks to `c`. The rule
resolver is left alone: `SelfSubjectRulesReview` answers from the original
one. A recommended-config function (`WithOpenAPIDefinitions` and the like)
cannot do this, since it runs before the options are applied, which
overwrite the authorizer.

## Project Structure

```
apiserver/
├── builder.go       # Builder pattern for API server construction
├── standalone.go    # WithStandalone: run without a Kubernetes API server
├── storage_decorator.go # WithStorageDecorator: wrap installed storage
├── resource.go      # Generic Resource() function for registration
├── resource/
│   └── object.go    # Core Object interface definitions
└── rest/
    ├── rest.go      # Storage creation utilities
    ├── strategy.go  # DefaultStrategy implementation
    └── interface.go # Optional behavior interfaces

envtest/
├── environment.go   # Test environment wrapper
└── context.go       # Test context utilities
```

## Development

```bash
# Run tests
make test

# Run linter
make lint

# Format code
make fmt

# Update dependencies
make mod
```

## License

Apache 2.0 - See [LICENSE](LICENSE) for details.
