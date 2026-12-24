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

	"github.com/NVIDIA/go-nvlib/pkg/nvpci"
	"github.com/sirupsen/logrus"
	"github.com/urfave/cli/v2"

	"github.com/NVIDIA/k8s-driver-manager/internal/nvpassthrough"
)

// newDriverCommand provides the legacy restore/verify operations through the
// current Go binary, which is the vfio-manage shipped in distroless images.
func newDriverCommand(logger *logrus.Logger, verify bool) *cli.Command {
	var all bool
	var deviceID string
	var driver string
	var hostRoot string
	command := &cli.Command{
		Name:  "restore",
		Usage: "Restore NVIDIA GPU device(s) to the NVIDIA driver",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "all", Aliases: []string{"a"}, Destination: &all},
			&cli.StringFlag{Name: "device-id", Aliases: []string{"d"}, Destination: &deviceID},
			&cli.StringFlag{Name: "host-root", EnvVars: []string{"HOST_ROOT"}, Value: "/", Destination: &hostRoot},
		},
		Before: func(c *cli.Context) error {
			if all == (deviceID != "") {
				return fmt.Errorf("specify exactly one of --all or --device-id")
			}
			if verify && driver != "nvidia" && driver != "vfio-pci" {
				return fmt.Errorf("--driver must be nvidia or vfio-pci")
			}
			return nil
		},
		Action: func(c *cli.Context) error {
			pci := nvpci.New(nvpci.WithLogger(logger))
			devices, err := pci.GetGPUs()
			if err != nil {
				return err
			}
			if deviceID != "" {
				device, err := pci.GetGPUByPciBusID(deviceID)
				if err != nil {
					return err
				}
				if device == nil || !device.IsGPU() {
					return fmt.Errorf("device %s is not an NVIDIA GPU", deviceID)
				}
				devices = []*nvpci.NvidiaPCIDevice{device}
			}
			passthrough := nvpassthrough.New(nvpassthrough.WithLogger(logger), nvpassthrough.WithHostRoot(hostRoot))
			for _, device := range devices {
				var err error
				if verify {
					err = passthrough.VerifyDriverBinding(device, driver)
				} else {
					err = passthrough.RestoreToNVIDIADriver(device)
				}
				if err != nil {
					return fmt.Errorf("device %s: %w", device.Address, err)
				}
			}
			return nil
		},
	}
	if verify {
		command.Name = "verify"
		command.Usage = "Verify NVIDIA GPU device driver bindings"
		command.Flags = append(command.Flags, &cli.StringFlag{Name: "driver", Aliases: []string{"m"}, Required: true, Destination: &driver})
	}
	return command
}
