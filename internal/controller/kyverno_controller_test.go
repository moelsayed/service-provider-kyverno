package controller

import (
	"context"
	"testing"
	"time"

	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	"github.com/openmcp-project/controller-utils/pkg/clusters"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/openmcp-project/opencontrolplane-runtime/pkg/serviceprovider"

	apiv1alpha1 "github.com/openmcp-project/service-provider-kyverno/api/v1alpha1"
)

func TestReconcileHelmReleaseStatus(t *testing.T) {
	const tenantNamespace = "tenant"
	readyCondition := func(status metav1.ConditionStatus) []metav1.Condition {
		return []metav1.Condition{{Type: "Ready", Status: status, Reason: "Reason", Message: "message"}}
	}
	staleReadyCondition := func(status metav1.ConditionStatus) []metav1.Condition {
		return []metav1.Condition{{Type: "Ready", Status: status, Reason: "Reason", Message: "message", ObservedGeneration: 1}}
	}

	tests := []struct {
		name             string
		conditions       []metav1.Condition
		generation       int64
		failureCount     int
		wantRequeueAfter time.Duration
		wantPhase        string
		wantFailureCount int
	}{
		{
			name:             "not yet processed by Flux requeues",
			wantRequeueAfter: progressCheckInterval,
			wantPhase:        serviceprovider.StatusPhaseProgressing,
		},
		{
			name:             "ready unknown requeues",
			conditions:       readyCondition(metav1.ConditionUnknown),
			wantRequeueAfter: progressCheckInterval,
			wantPhase:        serviceprovider.StatusPhaseProgressing,
		},
		{
			name:             "ready resets the failure count without requeue",
			conditions:       readyCondition(metav1.ConditionTrue),
			failureCount:     2,
			wantPhase:        serviceprovider.StatusPhaseReady,
			wantFailureCount: 0,
		},
		{
			name:             "failure below the limit requeues",
			conditions:       readyCondition(metav1.ConditionFalse),
			failureCount:     1,
			wantRequeueAfter: requeueAfterHelmReleaseFailure,
			wantFailureCount: 2,
		},
		{
			name:             "ready of an older generation requeues",
			conditions:       staleReadyCondition(metav1.ConditionTrue),
			generation:       2,
			failureCount:     2,
			wantRequeueAfter: progressCheckInterval,
			wantPhase:        serviceprovider.StatusPhaseProgressing,
			wantFailureCount: 2,
		},
		{
			name:             "failure of an older generation isn't counted",
			conditions:       staleReadyCondition(metav1.ConditionFalse),
			generation:       2,
			failureCount:     1,
			wantRequeueAfter: progressCheckInterval,
			wantPhase:        serviceprovider.StatusPhaseProgressing,
			wantFailureCount: 1,
		},
		{
			name:             "failure at the limit gives up",
			conditions:       readyCondition(metav1.ConditionFalse),
			failureCount:     helmReleaseMaxFailures - 1,
			wantFailureCount: helmReleaseMaxFailures,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scheme := runtime.NewScheme()
			if err := helmv2.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			hr := &helmv2.HelmRelease{
				ObjectMeta: metav1.ObjectMeta{Name: HelmReleaseName, Namespace: tenantNamespace, Generation: tc.generation},
				Status:     helmv2.HelmReleaseStatus{Conditions: tc.conditions},
			}
			platformClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(hr).Build()
			r := &KyvernoReconciler{PlatformCluster: clusters.NewTestClusterFromClient("platform", platformClient)}
			obj := &apiv1alpha1.Kyverno{}
			obj.Status.HelmReleaseFailureCount = tc.failureCount

			res, err := r.reconcileHelmReleaseStatus(context.Background(), obj, tenantNamespace)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.RequeueAfter != tc.wantRequeueAfter {
				t.Errorf("RequeueAfter: got %v, want %v", res.RequeueAfter, tc.wantRequeueAfter)
			}
			if tc.wantPhase != "" && obj.Status.Phase != tc.wantPhase {
				t.Errorf("phase: got %q, want %q", obj.Status.Phase, tc.wantPhase)
			}
			if obj.Status.HelmReleaseFailureCount != tc.wantFailureCount {
				t.Errorf("failure count: got %d, want %d", obj.Status.HelmReleaseFailureCount, tc.wantFailureCount)
			}
		})
	}
}
