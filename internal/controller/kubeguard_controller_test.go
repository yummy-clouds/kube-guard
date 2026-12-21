package controller

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	guardv1alpha1 "kube-guard/api/v1alpha1"
)

func newTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatalf("failed to register core scheme: %v", err)
	}
	if err := guardv1alpha1.AddToScheme(s); err != nil {
		t.Fatalf("failed to register guard scheme: %v", err)
	}
	return s
}

func compliantContainer(name string) corev1.Container {
	return corev1.Container{
		Name:  name,
		Image: "nginx:latest",
		Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("100m"),
				corev1.ResourceMemory: resource.MustParse("128Mi"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("200m"),
				corev1.ResourceMemory: resource.MustParse("256Mi"),
			},
		},
	}
}

func TestCheckPodResources(t *testing.T) {
	r := &KubeGuardReconciler{}

	t.Run("disabled rule returns no violations", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "bare-pod", Namespace: "default"},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "app", Image: "nginx"}},
			},
		}
		if got := r.checkPodResources(pod, false); len(got) != 0 {
			t.Fatalf("expected 0 violations when disabled, got %v", got)
		}
	})

	t.Run("compliant pod returns no violations", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "ok-pod", Namespace: "default"},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{compliantContainer("app")},
			},
		}
		if got := r.checkPodResources(pod, true); len(got) != 0 {
			t.Fatalf("expected 0 violations for compliant pod, got %v", got)
		}
	})

	t.Run("missing requests and limits reports all four", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "missing-pod", Namespace: "prod"},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{Name: "web", Image: "nginx"}},
			},
		}
		got := r.checkPodResources(pod, true)
		if len(got) != 4 {
			t.Fatalf("expected 4 violations, got %d: %v", len(got), got)
		}
		for _, v := range got {
			if !strings.HasPrefix(v, "prod/missing-pod: ") {
				t.Errorf("violation %q does not start with 'prod/missing-pod: '", v)
			}
		}
	})

	t.Run("zero resource quantities are treated as missing", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "zero-pod", Namespace: "staging"},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:  "worker",
					Image: "busybox",
					Resources: corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("0m"),
							corev1.ResourceMemory: resource.MustParse("0Mi"),
						},
						Limits: corev1.ResourceList{
							corev1.ResourceCPU:    resource.MustParse("0"),
							corev1.ResourceMemory: resource.MustParse("0"),
						},
					},
				}},
			},
		}
		got := r.checkPodResources(pod, true)
		if len(got) != 4 {
			t.Fatalf("expected 4 violations for zero resources, got %d: %v", len(got), got)
		}
	})

	t.Run("checks every container in multi-container pod", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "multi-pod", Namespace: "default"},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					compliantContainer("main"),
					{
						Name:  "sidecar",
						Image: "envoy",
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("50m"),
								corev1.ResourceMemory: resource.MustParse("64Mi"),
							},
							// Missing both limits
						},
					},
				},
			},
		}
		got := r.checkPodResources(pod, true)
		if len(got) != 2 {
			t.Fatalf("expected 2 violations for sidecar missing limits, got %d: %v", len(got), got)
		}
		for _, v := range got {
			if !strings.Contains(v, `"sidecar"`) {
				t.Errorf("expected violation to reference sidecar container, got %q", v)
			}
		}
	})
}

func TestReconcile_NotFound(t *testing.T) {
	scheme := newTestScheme(t)
	cl := fake.NewClientBuilder().WithScheme(scheme).Build()
	r := &KubeGuardReconciler{Client: cl, Scheme: scheme}

	res, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "missing", Namespace: "default"},
	})
	if err != nil {
		t.Fatalf("expected nil error for missing KubeGuard, got %v", err)
	}
	if res != (ctrl.Result{}) {
		t.Fatalf("expected empty Result for missing KubeGuard, got %+v", res)
	}
}

func TestReconcile_FallbackNamespaceAndStatusUpdate(t *testing.T) {
	scheme := newTestScheme(t)
	guard := &guardv1alpha1.KubeGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "guard-a", Namespace: "team-a"},
		Spec: guardv1alpha1.KubeGuardSpec{
			// TargetNamespaces intentionally omitted -> falls back to "team-a"
			Rules: guardv1alpha1.GuardRules{CheckResourceLimits: true},
		},
	}
	podInTarget := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "bad-pod", Namespace: "team-a"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "app", Image: "nginx"}},
		},
	}
	podInOther := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "ignored-pod", Namespace: "team-b"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "app", Image: "nginx"}},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&guardv1alpha1.KubeGuard{}).
		WithObjects(guard, podInTarget, podInOther).
		Build()

	r := &KubeGuardReconciler{Client: cl, Scheme: scheme}
	res, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "guard-a", Namespace: "team-a"},
	})
	if err != nil {
		t.Fatalf("unexpected reconcile error: %v", err)
	}
	if res.RequeueAfter != time.Minute {
		t.Fatalf("expected RequeueAfter=%v, got %v", time.Minute, res.RequeueAfter)
	}

	var updated guardv1alpha1.KubeGuard
	if err := cl.Get(context.Background(), types.NamespacedName{Name: "guard-a", Namespace: "team-a"}, &updated); err != nil {
		t.Fatalf("failed to fetch updated KubeGuard: %v", err)
	}
	if updated.Status.ViolationsFound != 4 {
		t.Fatalf("expected 4 violations, got %d (%v)", updated.Status.ViolationsFound, updated.Status.AuditLog)
	}
	if len(updated.Status.AuditLog) != 4 {
		t.Fatalf("expected 4 auditLog entries, got %d", len(updated.Status.AuditLog))
	}
	if updated.Status.LastCheckedTime == nil {
		t.Fatalf("expected LastCheckedTime to be set")
	}
	for _, entry := range updated.Status.AuditLog {
		if !strings.HasPrefix(entry, "team-a/bad-pod: ") {
			t.Errorf("unexpected audit entry: %q", entry)
		}
	}

	// Verify pod remained unchanged (read-only guarantee).
	var fetchedPod corev1.Pod
	if err := cl.Get(context.Background(), types.NamespacedName{Name: "bad-pod", Namespace: "team-a"}, &fetchedPod); err != nil {
		t.Fatalf("failed to fetch pod: %v", err)
	}
	if fetchedPod.ResourceVersion != podInTarget.ResourceVersion {
		t.Errorf("pod ResourceVersion changed from %q to %q; controller must be read-only",
			podInTarget.ResourceVersion, fetchedPod.ResourceVersion)
	}
}

func TestReconcile_ExplicitTargetNamespaces(t *testing.T) {
	scheme := newTestScheme(t)
	guard := &guardv1alpha1.KubeGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "multi-ns", Namespace: "ops"},
		Spec: guardv1alpha1.KubeGuardSpec{
			TargetNamespaces: []string{"ns-1", "ns-2"},
			Rules:            guardv1alpha1.GuardRules{CheckResourceLimits: true},
		},
	}
	p1 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p1", Namespace: "ns-1"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{compliantContainer("ok")},
		},
	}
	p2 := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p2", Namespace: "ns-2"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "bare", Image: "alpine"}},
		},
	}
	pOps := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p-ops", Namespace: "ops"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "bare", Image: "alpine"}},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&guardv1alpha1.KubeGuard{}).
		WithObjects(guard, p1, p2, pOps).
		Build()

	r := &KubeGuardReconciler{Client: cl, Scheme: scheme}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "multi-ns", Namespace: "ops"},
	}); err != nil {
		t.Fatalf("unexpected reconcile error: %v", err)
	}

	var updated guardv1alpha1.KubeGuard
	if err := cl.Get(context.Background(), types.NamespacedName{Name: "multi-ns", Namespace: "ops"}, &updated); err != nil {
		t.Fatalf("failed to fetch updated KubeGuard: %v", err)
	}
	if updated.Status.ViolationsFound != 4 {
		t.Fatalf("expected 4 violations from ns-2/p2 only, got %d (%v)", updated.Status.ViolationsFound, updated.Status.AuditLog)
	}
	for _, entry := range updated.Status.AuditLog {
		if !strings.HasPrefix(entry, "ns-2/p2: ") {
			t.Errorf("unexpected audit entry: %q", entry)
		}
	}
}

func TestReconcile_RuleDisabledClearsStatus(t *testing.T) {
	scheme := newTestScheme(t)
	guard := &guardv1alpha1.KubeGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "disabled-guard", Namespace: "default"},
		Spec: guardv1alpha1.KubeGuardSpec{
			Rules: guardv1alpha1.GuardRules{CheckResourceLimits: false},
		},
		Status: guardv1alpha1.KubeGuardStatus{
			ViolationsFound: 2,
			AuditLog:        []string{"default/old: stale"},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "bare", Namespace: "default"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{Name: "app", Image: "nginx"}},
		},
	}

	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&guardv1alpha1.KubeGuard{}).
		WithObjects(guard, pod).
		Build()

	r := &KubeGuardReconciler{Client: cl, Scheme: scheme}
	if _, err := r.Reconcile(context.Background(), ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "disabled-guard", Namespace: "default"},
	}); err != nil {
		t.Fatalf("unexpected reconcile error: %v", err)
	}

	var updated guardv1alpha1.KubeGuard
	if err := cl.Get(context.Background(), types.NamespacedName{Name: "disabled-guard", Namespace: "default"}, &updated); err != nil {
		t.Fatalf("failed to fetch updated KubeGuard: %v", err)
	}
	if updated.Status.ViolationsFound != 0 || len(updated.Status.AuditLog) != 0 {
		t.Fatalf("expected cleared status when rule disabled, got count=%d log=%v",
			updated.Status.ViolationsFound, updated.Status.AuditLog)
	}
	if updated.Status.LastCheckedTime == nil {
		t.Fatalf("expected LastCheckedTime to be updated even when rule disabled")
	}
}
