# NVIDIA Driver Manager For Kubernetes
The NVIDIA Driver Manager is a Kubernetes component which assist in seamless upgrades of NVIDIA Driver on each node of the cluster. This component ensure that all pre-requisites are met before driver upgrades can be performed using [NVIDIA GPU Driver](https://ngc.nvidia.com/containers/nvstaging:cloud-native:driver). Following are the actions performed by this component when upgrade is required.

1. Check for already installed kernel modules.
2. Perform Drain on the node ignoring Daemonset pods.
3. Evict GPU Operator components like Device-Plugin, GPU Feature Discovery, DCGM Exporter etc.
4. Unload kernel-modules.
5. Unmount Driver root filesystem mounted on the host previously under /run/nvidia/driver.
6. Uncordon the node.

These steps allows new versions can be easily installed in the Kubernetes cluster.

## EasyStack workload switching

GPU workload draining waits for the external workload controller to terminate GPU pods;
it does not delete or evict them. Both device-plugin resources and NVIDIA DRA claims
are checked. The DRA kubelet-plugin remains available until claim holders have exited.

With `NODE_NAME` and `OPERATOR_NAMESPACE` configured, run `driver-manager switch_driver`
to bind GPUs to VFIO when `nvidia.com/gpu.workload.config=vm-passthrough`.
This waits for `component=accelerator-feature-discovery` on the node, pauses GPU
operands (including `synapse.ecns.easystack.io/gpu.deploy.config-daemon`), waits for
GPU workloads, and then binds the GPUs and their auxiliary PCI functions.
An explicit `driver-manager switch_driver --restore` (or `-r`) restores GPUs to an
already installed NVIDIA driver and reprobes auxiliary functions for their native
drivers. Containerized driver installation continues to use `uninstall_driver`.

`vfio-manage` also supports `restore --all` and `verify --all --driver nvidia`
(or `--driver vfio-pci`). Use `--device-id <PCI address>` instead of `--all` to
select one GPU. Existing VFIO variant selection and NVSwitch options are retained.

## Contributions
[Read the document on contributions](CONTRIBUTING.md). 
You can contribute by opening a [pull request](https://help.github.com/en/articles/about-pull-requests).
Contributions must adhere to the [Code of Conduct](CODE_OF_CONDUCT.md).
