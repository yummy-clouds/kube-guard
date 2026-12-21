package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	guardv1alpha1 "kube-guard/api/v1alpha1"
)

const requeueInterval = time.Minute

// KubeGuardReconciler reconciles a KubeGuard object in read-only audit mode.
type KubeGuardReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=guard.yummy-clouds.io,resources=kubeguards,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=guard.yummy-clouds.io,resources=kubeguards/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=guard.yummy-clouds.io,resources=kubeguards/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch

// Reconcile inspects pods in the configured target namespaces and updates KubeGuard status
// with any missing or zero CPU/memory requests or limits.
func (r *KubeGuardReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	var guard guardv1alpha1.KubeGuard
	if err := r.Get(ctx, req.NamespacedName, &guard); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	targetNamespaces := guard.Spec.TargetNamespaces
	if len(targetNamespaces) == 0 {
		targetNamespaces = []string{req.Namespace}
	}

	var violations []string
	for _, ns := range targetNamespaces {
		var podList corev1.PodList
		if err := r.List(ctx, &podList, client.InNamespace(ns)); err != nil {
			logger.Error(err, "failed to list pods in namespace", "namespace", ns)
			return ctrl.Result{}, err
		}

		for i := range podList.Items {
			pod := &podList.Items[i]
			violations = append(violations, r.checkPodResources(pod, guard.Spec.Rules.CheckResourceLimits)...)
		}
	}

	now := metav1.Now()
	guard.Status.ViolationsFound = len(violations)
	guard.Status.LastCheckedTime = &now
	guard.Status.AuditLog = violations

	if err := r.Status().Update(ctx, &guard); err != nil {
		logger.Error(err, "failed to update KubeGuard status")
		return ctrl.Result{}, err
	}

	logger.Info("completed pod resource audit",
		"namespaces", targetNamespaces,
		"violationsFound", guard.Status.ViolationsFound,
	)

	return ctrl.Result{RequeueAfter: requeueInterval}, nil
}

// checkPodResources checks every container in a pod for missing or zero CPU and memory
// requests and limits when enabled.
func (r *KubeGuardReconciler) checkPodResources(pod *corev1.Pod, enabled bool) []string {
	if !enabled {
		return nil
	}

	var findings []string
	for _, container := range pod.Spec.Containers {
		if qty, ok := container.Resources.Requests[corev1.ResourceCPU]; !ok || qty.IsZero() {
			findings = append(findings, fmt.Sprintf("%s/%s: container %q is missing CPU request", pod.Namespace, pod.Name, container.Name))
		}
		if qty, ok := container.Resources.Requests[corev1.ResourceMemory]; !ok || qty.IsZero() {
			findings = append(findings, fmt.Sprintf("%s/%s: container %q is missing memory request", pod.Namespace, pod.Name, container.Name))
		}
		if qty, ok := container.Resources.Limits[corev1.ResourceCPU]; !ok || qty.IsZero() {
			findings = append(findings, fmt.Sprintf("%s/%s: container %q is missing CPU limit", pod.Namespace, pod.Name, container.Name))
		}
		if qty, ok := container.Resources.Limits[corev1.ResourceMemory]; !ok || qty.IsZero() {
			findings = append(findings, fmt.Sprintf("%s/%s: container %q is missing memory limit", pod.Namespace, pod.Name, container.Name))
		}
	}

	return findings
}

// SetupWithManager sets up the controller with the Manager.
func (r *KubeGuardReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&guardv1alpha1.KubeGuard{}).
		Named("kubeguard").
		Complete(r)
}
