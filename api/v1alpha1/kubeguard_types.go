package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GuardRules defines the auditing rules evaluated by a KubeGuard resource.
type GuardRules struct {
	// CheckResourceLimits enables auditing containers for missing or zero CPU/memory requests and limits.
	CheckResourceLimits bool `json:"checkResourceLimits,omitempty"`
}

// KubeGuardSpec defines the desired state of KubeGuard.
type KubeGuardSpec struct {
	// TargetNamespaces lists the namespaces to audit for pod resource violations.
	// When empty, the controller falls back to the KubeGuard resource's own namespace.
	TargetNamespaces []string `json:"targetNamespaces,omitempty"`

	// Rules configures which read-only checks to run during reconciliation.
	Rules GuardRules `json:"rules,omitempty"`
}

// KubeGuardStatus defines the observed state of KubeGuard.
type KubeGuardStatus struct {
	// ViolationsFound is the total number of violations detected during the last audit cycle.
	ViolationsFound int `json:"violationsFound,omitempty"`

	// LastCheckedTime records when the last pod audit completed.
	LastCheckedTime *metav1.Time `json:"lastCheckedTime,omitempty"`

	// AuditLog contains human-readable violation entries formatted as "<namespace>/<pod-name>: <reason>".
	AuditLog []string `json:"auditLog,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// KubeGuard is the Schema for the kubeguards API.
type KubeGuard struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   KubeGuardSpec   `json:"spec,omitempty"`
	Status KubeGuardStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// KubeGuardList contains a list of KubeGuard.
type KubeGuardList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []KubeGuard `json:"items"`
}

func init() {
	SchemeBuilder.Register(&KubeGuard{}, &KubeGuardList{})
}
