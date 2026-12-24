//go:build !darwin && !windows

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

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestSwitchDriver(t *testing.T) {
	for _, test := range []struct {
		name                             string
		restore, bindFails, alreadyBound bool
		wantCommands                     string
		wantPatches                      int32
		wantError                        bool
	}{
		{name: "restore overrides passthrough label", restore: true, wantCommands: "verify --all --driver nvidia\nrestore --all\n"},
		{name: "already bound", alreadyBound: true, wantCommands: "verify --all --driver vfio-pci\n"},
		{name: "switch pauses and resumes config daemon", wantCommands: "verify --all --driver vfio-pci\nbind --all --host-root /host\n", wantPatches: 2},
		{name: "binding failure resumes config daemon", bindFails: true, wantCommands: "verify --all --driver vfio-pci\nbind --all --host-root /host\n", wantPatches: 2, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			// Substitute the external helper so the test never touches real PCI devices.
			helper := `#!/bin/sh
printf '%s\n' "$*" >> "$VFIO_TEST_LOG"
if [ "$1" = verify ]; then exit "$VFIO_VERIFY_STATUS"; fi
if [ "$1" = bind ]; then exit "$VFIO_BIND_STATUS"; fi
exit 0
`
			require.NoError(t, os.WriteFile(filepath.Join(dir, "vfio-manage"), []byte(helper), 0o700)) //nolint:gosec // The isolated test helper must be executable.
			logPath := filepath.Join(dir, "commands")
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("VFIO_TEST_LOG", logPath)
			t.Setenv("VFIO_VERIFY_STATUS", "1")
			if test.alreadyBound {
				t.Setenv("VFIO_VERIFY_STATUS", "0")
			}
			t.Setenv("VFIO_BIND_STATUS", "0")
			if test.bindFails {
				t.Setenv("VFIO_BIND_STATUS", "1")
			}
			var patches atomic.Int32
			var daemonWaits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api/v1/namespaces/gpu-operator/pods" {
					pods := corev1.PodList{}
					if r.URL.Query().Get("labelSelector") == "component=accelerator-feature-discovery" {
						pods.Items = []corev1.Pod{{Status: corev1.PodStatus{Phase: corev1.PodRunning}}}
					}
					if r.URL.Query().Get("labelSelector") == "component=gpu-config-daemon" {
						daemonWaits.Add(1)
					}
					require.NoError(t, json.NewEncoder(w).Encode(&pods))
					return
				}
				require.Equal(t, "/api/v1/nodes/gpu-node", r.URL.Path)
				if r.Method == http.MethodPatch {
					var patch struct {
						Metadata struct {
							Labels map[string]string `json:"labels"`
						} `json:"metadata"`
					}
					require.NoError(t, json.NewDecoder(r.Body).Decode(&patch))
					expected := pausedStr
					if patches.Add(1) > 1 {
						expected = "true"
					}
					require.Equal(t, expected, patch.Metadata.Labels[configDaemonDeployLabel])
				}
				require.NoError(t, json.NewEncoder(w).Encode(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "gpu-node", Labels: map[string]string{gpuWorkloadConfigLabel: "vm-passthrough", configDaemonDeployLabel: "true"}}}))
			}))
			defer server.Close()
			kubeconfig := filepath.Join(dir, "kubeconfig")
			require.NoError(t, clientcmd.WriteToFile(clientcmdapi.Config{
				Clusters: map[string]*clientcmdapi.Cluster{"test": {Server: server.URL}},
				Contexts: map[string]*clientcmdapi.Context{"test": {Cluster: "test"}}, CurrentContext: "test",
			}, kubeconfig))
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			dm, err := newDriverManager(ctx, &config{nodeName: "gpu-node", operatorNamespace: "gpu-operator", kubeconfig: kubeconfig}, &componentState{}, discardLogger())
			require.NoError(t, err)
			err = dm.switchDriver(test.restore)
			if test.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			commands, err := os.ReadFile(logPath)
			require.NoError(t, err)
			require.Equal(t, test.wantCommands, string(commands))
			require.Equal(t, test.wantPatches, patches.Load())
			if test.wantPatches > 0 {
				require.Equal(t, int32(1), daemonWaits.Load())
			}
		})
	}
}
