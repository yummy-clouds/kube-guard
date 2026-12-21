# feat: monitor pods and detect missing CPU/memory requests and limits

Closes #<issue-number>

## Summary

Implements **Phase 1 MVP** of the `kube-guard` Kubernetes Operator using Kubebuilder v4 layout and `controller-runtime` (`v0.25.3`). Adds a `KubeGuard` custom resource (`guard.yummy-clouds.io/v1alpha1`) and a read-only reconciler that periodically audits pods across configured target namespaces and reports missing or zero CPU/memory `requests` and `limits` in `status`.

Because the repository did not yet have a Kubebuilder scaffold (and `kubebuilder`, `kustomize`, and `gh` were not installed locally), this PR also adds the minimal Kubebuilder project structure (`PROJECT`, `Makefile`, `cmd/main.go`, `config/crd`, `config/rbac`, `config/samples`) while leaving the existing root HTTP server (`main.go` and `routes/route.go`) untouched.

## Changes

### API Types & Generated Code
- `api/v1alpha1/groupversion_info.go` — Registers `guard.yummy-clouds.io/v1alpha1` scheme builder and group version.
- `api/v1alpha1/kubeguard_types.go` — Defines `GuardRules`, `KubeGuardSpec`, `KubeGuardStatus`, `KubeGuard` (with `// +kubebuilder:subresource:status`), and `KubeGuardList`.
- `api/v1alpha1/zz_generated.deepcopy.go` — Generated DeepCopy methods via `controller-gen v0.23.0`.

### Controller & Entrypoint
- `internal/controller/kubeguard_controller.go` — Implements `KubeGuardReconciler` with:
  - RBAC markers (`kubeguards` full CRUD, `kubeguards/status` get/update/patch, `kubeguards/finalizers` update, core `pods` strictly read-only `get;list;watch`).
  - `apierrors.IsNotFound` handling returning `ctrl.Result{}, nil`.
  - `targetNamespaces` resolution with fallback to `req.Namespace` when empty.
  - Read-only pod listing via `r.List(ctx, &podList, client.InNamespace(ns))`.
  - `checkPodResources(pod *corev1.Pod, enabled bool) []string` helper inspecting every container for missing or zero CPU/memory `requests` and `limits`.
  - Violation messages formatted as `"<namespace>/<pod-name>: <reason>"`.
  - Status update via `r.Status().Update(ctx, &guard)` (`violationsFound`, `lastCheckedTime`, `auditLog`).
  - Periodic requeue with `ctrl.Result{RequeueAfter: time.Minute}`.
- `internal/controller/kubeguard_controller_test.go` — Unit tests covering `checkPodResources` and `Reconcile` using `controller-runtime` fake client (missing CR, namespace fallback, multi-namespace scoping, disabled rule clearing stale status, read-only pod verification).
- `cmd/main.go` — Operator manager entrypoint with metrics, healthz/readyz probes, leader election flags, and signal handling.

### Scaffolding & Manifests
- `PROJECT` — Kubebuilder v4 metadata (`guard.yummy-clouds.io`, `KubeGuard`, `v1alpha1`, module `kube-guard`).
- `Makefile` — Targets for `controller-gen` (`v0.23.0`), `manifests`, `generate`, `fmt`, `vet`, `test`, `build`, and `run`.
- `config/crd/bases/guard.yummy-clouds.io_kubeguards.yaml` — Generated CRD manifest with `subresources.status: {}`.
- `config/rbac/role.yaml` — Generated `ClusterRole` (`manager-role`) with strictly read-only pod access.
- `config/samples/guard_v1alpha1_kubeguard.yaml` — Sample `KubeGuard` custom resource manifest.
- `go.mod` / `go.sum` — Added `sigs.k8s.io/controller-runtime v0.25.3` and Kubernetes API/client dependencies (`v0.37.0`).
- `.gitignore` — Added `bin` to ignore local `controller-gen` and compiled `manager` binary.

## Verification

```bash
make generate manifests && go mod tidy && make build
go test -v ./...
```

Results:
- `controller-gen object` and `controller-gen rbac crd webhook` succeeded with no errors.
- `go fmt ./...` and `go vet ./...` passed cleanly.
- `go build -o bin/manager cmd/main.go` compiled successfully.
- `go test -v ./...` passed all tests in `kube-guard/internal/controller`:
  - `TestCheckPodResources` (5 subtests: disabled, compliant, missing all four, zero quantities, multi-container)
  - `TestReconcile_NotFound`
  - `TestReconcile_FallbackNamespaceAndStatusUpdate`
  - `TestReconcile_ExplicitTargetNamespaces`
  - `TestReconcile_RuleDisabledClearsStatus`

---

## Feature Detailing

### Overview
`kube-guard` Phase 1 provides continuous, **non-destructive (read-only)** auditing of pod compute resource hygiene. Cluster operators declare a `KubeGuard` policy specifying which namespaces to scan and whether resource-limit auditing is enabled. The controller periodically evaluates running pods and writes structured audit findings back to the `KubeGuard` status subresource.

### Custom Resource Definition (`guard.yummy-clouds.io/v1alpha1`)

| Field | Type | Description |
| :--- | :--- | :--- |
| `spec.targetNamespaces` | `[]string` | Namespaces to inspect for pod violations. If empty or omitted, defaults to the `KubeGuard` object's own namespace. |
| `spec.rules.checkResourceLimits` | `bool` | Enables checking every container for missing or zero CPU/memory `requests` and `limits`. |
| `status.violationsFound` | `int` | Total number of violation entries recorded in the latest audit cycle. |
| `status.lastCheckedTime` | `*metav1.Time` | RFC3339 timestamp of the last completed reconciliation cycle. |
| `status.auditLog` | `[]string` | List of human-readable violation strings formatted as `"<namespace>/<pod-name>: <reason>"`. |

Example CR:

```yaml
apiVersion: guard.yummy-clouds.io/v1alpha1
kind: KubeGuard
metadata:
  name: kubeguard-sample
  namespace: default
spec:
  targetNamespaces:
    - default
  rules:
    checkResourceLimits: true
```

### Reconciliation Flow

```text
KubeGuard event or 1m requeue
        │
        ▼
Fetch KubeGuard (NotFound -> return empty Result, nil)
        │
        ▼
Resolve targetNamespaces (empty -> [req.Namespace])
        │
        ▼
For each namespace: r.List(pods, InNamespace(ns))   [read-only]
        │
        ▼
For each pod: checkPodResources(pod, rules.checkResourceLimits)
  ├─ checks requests.cpu     (missing or IsZero)
  ├─ checks requests.memory  (missing or IsZero)
  ├─ checks limits.cpu       (missing or IsZero)
  └─ checks limits.memory    (missing or IsZero)
        │
        ▼
Update guard.Status (ViolationsFound, LastCheckedTime, AuditLog)
        │
        ▼
Return ctrl.Result{RequeueAfter: time.Minute}, nil
```

### Violation Detection Rules & Format
For each container in `pod.Spec.Containers` when `checkResourceLimits` is `true`:
- Key absent from map **or** `qty.IsZero()` (covers explicit `0`, `0m`, `0Mi`) triggers a finding.
- Message format:
  - `"<namespace>/<pod-name>: container \"<container-name>\" is missing CPU request"`
  - `"<namespace>/<pod-name>: container \"<container-name>\" is missing memory request"`
  - `"<namespace>/<pod-name>: container \"<container-name>\" is missing CPU limit"`
  - `"<namespace>/<pod-name>: container \"<container-name>\" is missing memory limit"`
- When `checkResourceLimits` is `false`, `violations` stays empty (`nil`), clearing stale entries from `status.auditLog` while still updating `status.lastCheckedTime`.

### Security & RBAC Posture
- Generated `ClusterRole` (`manager-role`) grants strictly **read-only** permissions (`get`, `list`, `watch`) on core `pods`.
- Write permissions are scoped exclusively to `kubeguards`, `kubeguards/status`, and `kubeguards/finalizers` in the `guard.yummy-clouds.io` API group.
- Pods are never mutated, evicted, or deleted.

### Edge Cases & Error Handling
- **Deleted `KubeGuard`**: `apierrors.IsNotFound` returns `ctrl.Result{}, nil` to avoid spurious requeues.
- **Transient API errors**: Failures during `Get`, `List`, or `Status().Update` return the error so `controller-runtime` applies exponential backoff retry.
- **Nil resource maps**: Safe map lookup (`qty, ok := container.Resources.Requests[...]`) avoids panics on pods without `resources` blocks.
- **Stale findings**: Recomputing the full `violations` slice each cycle ensures resolved or deleted pods disappear from `auditLog` on the next reconcile.

### Limitations & Planned Follow-ups
- Audits `pod.Spec.Containers` only (does not yet inspect `initContainers` or `ephemeralContainers`).
- Periodic polling via `RequeueAfter: time.Minute`; watching `Pod` events directly with an event mapper could provide near-real-time updates in a later phase.
- `auditLog` is currently unbounded; large clusters may warrant truncation or pagination in CRD status to stay under the Kubernetes 1.5 MiB etcd object size limit.
- Future phases can build on this CRD with Prometheus metrics, Kubernetes `Event` emission, Validating/Mutating webhooks, or deployment manifests (`config/manager`, `config/default`).
