/*
 * Copyright (c) NVIDIA CORPORATION.  All rights reserved.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package kubernetes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestWaitForGPUPodsDoesNotEvictWorkloads(t *testing.T) {
	for _, test := range []struct {
		name    string
		phase   corev1.PodPhase
		dra     bool
		waiting bool
	}{
		{"running GPU", corev1.PodRunning, false, true},
		{"terminal GPU", corev1.PodSucceeded, false, false},
		{"failed GPU", corev1.PodFailed, false, false},
		{"running DRA", corev1.PodRunning, true, true},
		{"terminal DRA", corev1.PodSucceeded, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			claimName := "gpu-claim"
			pod := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "workload", Namespace: "default"}, Status: corev1.PodStatus{Phase: test.phase}}
			if test.dra {
				pod.Spec.ResourceClaims = []corev1.PodResourceClaim{{Name: "gpu", ResourceClaimName: &claimName}}
			} else {
				pod.Spec.Containers = []corev1.Container{{Name: "gpu", Resources: corev1.ResourceRequirements{Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")}}}}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodGet, r.Method, "waiting must not mutate workloads")
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/v1/pods" {
					require.Equal(t, "spec.nodeName=gpu-node", r.URL.Query().Get("fieldSelector"))
					require.NoError(t, json.NewEncoder(w).Encode(&corev1.PodList{Items: []corev1.Pod{pod}}))
					return
				}
				require.Equal(t, "/apis/resource.k8s.io/v1/namespaces/default/resourceclaims/gpu-claim", r.URL.Path)
				claim := resourcev1.ResourceClaim{Status: resourcev1.ResourceClaimStatus{Allocation: &resourcev1.AllocationResult{Devices: resourcev1.DeviceAllocationResult{Results: []resourcev1.DeviceRequestAllocationResult{{Driver: nvidiaDRADriverName}}}}}}
				require.NoError(t, json.NewEncoder(w).Encode(&claim))
			}))
			defer server.Close()
			clientset, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
			require.NoError(t, err)
			c := &Client{ctx: ctx, clientset: clientset, log: discardLogger()}
			err = c.WaitForGPUPodsTermination("gpu-node")
			if test.waiting {
				require.ErrorIs(t, err, context.DeadlineExceeded)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestWaitForRunningPodIgnoresTerminatingDependency(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	now := metav1.Now()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "component=accelerator-feature-discovery", r.URL.Query().Get("labelSelector"))
		require.Equal(t, "spec.nodeName=gpu-node", r.URL.Query().Get("fieldSelector"))
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(&corev1.PodList{Items: []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &now}, Status: corev1.PodStatus{Phase: corev1.PodRunning}}}}))
	}))
	defer server.Close()
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	require.NoError(t, err)
	c := &Client{ctx: ctx, clientset: clientset, log: discardLogger()}
	require.ErrorIs(t, c.WaitForRunningPod(map[string]string{"component": "accelerator-feature-discovery"}, "gpu-operator", "gpu-node"), context.DeadlineExceeded)
}
