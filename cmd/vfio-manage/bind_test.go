//go:build !darwin && !windows

package main

import (
	"errors"
	"testing"

	"github.com/NVIDIA/go-nvlib/pkg/nvpci"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"

	"github.com/NVIDIA/k8s-driver-manager/internal/nvpassthrough"
)

type failingBinder struct {
	nvpassthrough.Interface
	err   error
	calls int
}

func (b *failingBinder) BindToVFIODriver(*nvpci.NvidiaPCIDevice) error {
	b.calls++
	return b.err
}

func TestBindAllReportsFailures(t *testing.T) {
	failure := errors.New("device is busy")
	binder := &failingBinder{err: failure}
	command := bindCommand{
		logger: logrus.New(),
		nvpci: &nvpci.InterfaceMock{GetGPUsFunc: func() ([]*nvpci.NvidiaPCIDevice, error) {
			return []*nvpci.NvidiaPCIDevice{{Address: "0000:01:00.0"}, {Address: "0000:02:00.0"}}, nil
		}},
		nvpassthrough: binder,
	}
	require.ErrorIs(t, command.bindAll(), failure)
	require.Equal(t, 2, binder.calls)
}
