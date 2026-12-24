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
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func (dm *DriverManager) runVFIOManage(args ...string) error {
	cmd := exec.CommandContext(dm.ctx, "vfio-manage", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (dm *DriverManager) switchDriver(restore bool) (err error) {
	if err := dm.kubeClient.WaitForRunningPod(map[string]string{"component": "accelerator-feature-discovery"}, dm.config.operatorNamespace, dm.config.nodeName); err != nil {
		return fmt.Errorf("failed to wait for accelerator-feature-discovery: %w", err)
	}
	if err := dm.fetchCurrentLabels(); err != nil {
		return err
	}
	workload, err := dm.kubeClient.GetNodeLabelValue(dm.config.nodeName, gpuWorkloadConfigLabel)
	if err != nil {
		return err
	}
	dm.log.Infof("Current GPU workload configuration: %s", workload)
	// An explicit restore takes precedence over a stale vm-passthrough label.
	driver := "nvidia"
	if !restore && workload == "vm-passthrough" {
		driver = "vfio-pci"
	}
	if err := dm.runVFIOManage("verify", "--all", "--driver", driver); err == nil {
		dm.log.Infof("All GPUs are already bound to %s", driver)
		return nil
	}
	if restore {
		return dm.runVFIOManage("restore", "--all")
	}
	// In container mode uninstall_driver prepares devices for the subsequent
	// NVIDIA driver installation. Only passthrough mode binds devices here.
	if workload != "vm-passthrough" {
		return fmt.Errorf("GPU workload configuration %q requires NVIDIA driver installation; run uninstall_driver or switch_driver --restore", workload)
	}
	if err := dm.fetchAutoUpgradeAnnotation(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			dm.cleanupOnFailure()
		}
	}()
	if err := dm.evictAllGPUOperatorComponents(); err != nil {
		return err
	}
	if dm.isGPUPodEvictionEnabled() || (dm.components.draDriverDeployed != "" && dm.isAutoDrainEnabled()) {
		if err := dm.cordonNode(); err != nil {
			return err
		}
		if err := dm.nvDrainNode(); err != nil {
			return err
		}
	}
	// Keep the DRA plugin alive until every claim holder has released its GPU.
	if dm.components.draDriverDeployed != "" {
		holders, err := dm.kubeClient.GetGPUResourceClaimHolders(dm.config.nodeName)
		if err != nil {
			return err
		}
		if len(holders) > 0 {
			return fmt.Errorf("cannot switch driver while GPU resource claims are held by %s", strings.Join(holders, ", "))
		}
		if err := dm.evictKubeletPlugin(); err != nil {
			return err
		}
	}
	// The current VFIO implementation loads the best matching host VFIO module,
	// including vendor-specific variants, and handles every auxiliary function.
	if err := dm.runVFIOManage("bind", "--all", "--host-root", "/host"); err != nil {
		return fmt.Errorf("failed to bind GPUs to VFIO: %w", err)
	}
	if dm.isGPUDirectRDMAEnabled() {
		if err := dm.waitForMofedDriver(); err != nil {
			return err
		}
	}
	if dm.isGPUPodEvictionEnabled() || dm.isAutoDrainEnabled() {
		if err := dm.uncordonNode(); err != nil {
			return err
		}
	}
	return dm.rescheduleGPUOperatorComponents()
}
