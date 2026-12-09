/*
Copyright 2022 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package utils_test

import (
	"fmt"
	"strings"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	infrav1 "sigs.k8s.io/cluster-api-provider-cloudstack/api/v1beta4"
	"sigs.k8s.io/cluster-api-provider-cloudstack/controllers/utils"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
)

const (
	testClusterName  = "palette-iso-dyn-0udczba4vn"
	testClusterUID   = types.UID("11111111-1111-1111-1111-111111111111")
	testMachineSet   = "palette-iso-dyn-0udczba4vn-workers-md-0-abc12"
	testMachineSetID = types.UID("22222222-2222-2222-2222-222222222222")
)

func workerMachine(affinity string) infrav1.CloudStackMachine {
	return infrav1.CloudStackMachine{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "worker-1"},
		Spec: infrav1.CloudStackMachineSpec{
			Affinity:          affinity,
			FailureDomainName: testClusterName + "-fd-1",
		},
	}
}

func capiWorker(machineSetName string, machineSetUID types.UID) *clusterv1.Machine {
	return &clusterv1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			OwnerReferences: []metav1.OwnerReference{{
				Kind: "MachineSet",
				Name: machineSetName,
				UID:  machineSetUID,
			}},
		},
	}
}

func capiCluster(name string, uid types.UID) *clusterv1.Cluster {
	return &clusterv1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: name, UID: uid}}
}

var _ = ginkgo.Describe("BoundAffinityGroupName", func() {
	ginkgo.It("returns the legacy name unchanged when it fits CloudStack's limit", func() {
		name := strings.Repeat("a", utils.MaxAffinityGroupNameLength)

		gomega.Expect(utils.BoundAffinityGroupName(name)).To(gomega.Equal(name))
	})

	ginkgo.It("bounds a longer name to the proven-safe length", func() {
		name := strings.Repeat("a", utils.MaxAffinityGroupNameLength+1)

		gomega.Expect(utils.BoundAffinityGroupName(name)).To(gomega.HaveLen(utils.BoundAffinityGroupNameLength))
	})

	ginkgo.It("is deterministic and keeps different names apart", func() {
		first := strings.Repeat("a", 300) + "one"
		second := strings.Repeat("a", 300) + "two"

		gomega.Expect(utils.BoundAffinityGroupName(first)).To(gomega.Equal(utils.BoundAffinityGroupName(first)))
		gomega.Expect(utils.BoundAffinityGroupName(first)).ToNot(gomega.Equal(utils.BoundAffinityGroupName(second)))
	})

	ginkgo.It("gives the same name whatever the case of the input", func() {
		name := testClusterName + "-" + string(testClusterUID) + "-ProAffinity-" + strings.Repeat("p", 200)

		gomega.Expect(utils.BoundAffinityGroupName(name)).To(gomega.Equal(utils.BoundAffinityGroupName(strings.ToLower(name))))
	})

	ginkgo.It("keeps the cluster name in the readable prefix", func() {
		name := testClusterName + "-" + strings.Repeat("b", 300)

		gomega.Expect(utils.BoundAffinityGroupName(name)).To(gomega.HavePrefix(testClusterName + "-"))
	})
})

var _ = ginkgo.Describe("GenerateAffinityGroupName", func() {
	ginkgo.It("returns the legacy name for a worker group that fits the limit", func() {
		name, err := utils.GenerateAffinityGroupName(
			workerMachine(infrav1.ProAffinity),
			capiWorker(testMachineSet, testMachineSetID),
			capiCluster(testClusterName, testClusterUID))

		gomega.Expect(err).ToNot(gomega.HaveOccurred())
		gomega.Expect(name).To(gomega.Equal(
			"palette-iso-dyn-0udczba4vn-11111111-1111-1111-1111-111111111111-ProAffinity-" +
				"palette-iso-dyn-0udczba4vn-workers-md-0-abc12-22222222-2222-2222-2222-222222222222-" +
				"palette-iso-dyn-0udczba4vn-fd-1"))
	})

	ginkgo.It("returns the legacy name for a control plane group that fits the limit", func() {
		machine := workerMachine(infrav1.AntiAffinity)
		capiMachine := &clusterv1.Machine{
			ObjectMeta: metav1.ObjectMeta{
				Labels:          map[string]string{"cluster.x-k8s.io/control-plane": ""},
				OwnerReferences: []metav1.OwnerReference{{Kind: "KubeadmControlPlane", Name: "cp", UID: "33333333-3333-3333-3333-333333333333"}},
			},
		}

		name, err := utils.GenerateAffinityGroupName(machine, capiMachine, capiCluster(testClusterName, testClusterUID))

		gomega.Expect(err).ToNot(gomega.HaveOccurred())
		gomega.Expect(name).To(gomega.Equal(
			"palette-iso-dyn-0udczba4vn-11111111-1111-1111-1111-111111111111-AntiAffinity-" +
				"KubeadmControlPlane-palette-iso-dyn-0udczba4vn-fd-1"))
	})

	ginkgo.It("stays within the limit for a long cluster name and a long pool name", func() {
		clusterName := strings.Repeat("c", 35)
		machineSet := clusterName + "-" + strings.Repeat("p", 40)
		machine := workerMachine(infrav1.ProAffinity)
		cluster := capiCluster(clusterName, testClusterUID)

		name, err := utils.GenerateAffinityGroupName(machine, capiWorker(machineSet, testMachineSetID), cluster)

		gomega.Expect(err).ToNot(gomega.HaveOccurred())
		gomega.Expect(name).To(gomega.HaveLen(utils.BoundAffinityGroupNameLength))
		gomega.Expect(name).To(gomega.ContainSubstring(string(testClusterUID)))
	})

	ginkgo.It("gives different names to different pools of the same cluster", func() {
		cluster := capiCluster(testClusterName, testClusterUID)
		names := map[string]struct{}{}
		for i := 0; i < 3; i++ {
			machineSet := strings.Repeat("pool", 40) + fmt.Sprint(i)
			name, err := utils.GenerateAffinityGroupName(
				workerMachine(infrav1.ProAffinity),
				capiWorker(machineSet, types.UID(fmt.Sprintf("2222222%d-2222-2222-2222-222222222222", i))),
				cluster)
			gomega.Expect(err).ToNot(gomega.HaveOccurred())
			gomega.Expect(name).To(gomega.HaveLen(utils.BoundAffinityGroupNameLength))
			names[name] = struct{}{}
		}

		gomega.Expect(names).To(gomega.HaveLen(3))
	})

	ginkgo.It("gives different names to the same pool in clusters whose UIDs differ", func() {
		longPool := strings.Repeat("pool", 60)
		machine := workerMachine(infrav1.ProAffinity)

		first, err := utils.GenerateAffinityGroupName(machine, capiWorker(longPool, testMachineSetID),
			capiCluster(testClusterName, testClusterUID))
		gomega.Expect(err).ToNot(gomega.HaveOccurred())
		second, err := utils.GenerateAffinityGroupName(machine, capiWorker(longPool, testMachineSetID),
			capiCluster(testClusterName, types.UID("44444444-4444-4444-4444-444444444444")))
		gomega.Expect(err).ToNot(gomega.HaveOccurred())

		gomega.Expect(first).ToNot(gomega.Equal(second))
	})

	ginkgo.It("fails when the machine has no managing owner", func() {
		_, err := utils.GenerateAffinityGroupName(
			workerMachine(infrav1.ProAffinity),
			&clusterv1.Machine{},
			capiCluster(testClusterName, testClusterUID))

		gomega.Expect(err).To(gomega.HaveOccurred())
	})
})
