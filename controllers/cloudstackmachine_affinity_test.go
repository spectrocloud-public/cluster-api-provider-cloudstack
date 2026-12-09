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

package controllers

import (
	"context"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	infrav1 "sigs.k8s.io/cluster-api-provider-cloudstack/api/v1beta4"
	"sigs.k8s.io/cluster-api-provider-cloudstack/controllers/utils"
	clusterv1 "sigs.k8s.io/cluster-api/api/core/v1beta2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	affinityTestClusterName = "palette-iso-dyn-0udczba4vn"
	affinityTestClusterUID  = types.UID("11111111-1111-1111-1111-111111111111")
	affinityTestMachineUID  = types.UID("22222222-2222-2222-2222-222222222222")
)

// affinityTestMachineSet is long enough that the legacy group name for this machine set is over
// MaxAffinityGroupNameLength, which is the case the heal path exists for.
var affinityTestMachineSet = affinityTestClusterName + "-workers-md-0-" + strings.Repeat("p", 90)

// overLongAffinityGroupName builds the same legacy name GenerateAffinityGroupName builds for the
// machine set the test runner sets up.
func overLongAffinityGroupName() string {
	return fmt.Sprintf("%s-%s-%s-%s-%s-%s",
		affinityTestClusterName, affinityTestClusterUID, "ProAffinity",
		affinityTestMachineSet, affinityTestMachineUID, affinityTestClusterName+"-fd-1")
}

func newAffinityTestRunner(t *testing.T, machine *infrav1.CloudStackMachine, groups ...client.Object) *CloudStackMachineReconciliationRunner {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := infrav1.AddToScheme(scheme); err != nil {
		t.Fatalf("adding CloudStack types to scheme: %v", err)
	}
	r := NewCSMachineReconciliationRunner()
	r.K8sClient = fake.NewClientBuilder().WithScheme(scheme).WithObjects(groups...).Build()
	r.RequestCtx = context.Background()
	r.ReconciliationSubject = machine
	r.CAPICluster = &clusterv1.Cluster{ObjectMeta: metav1.ObjectMeta{
		Name: affinityTestClusterName, UID: affinityTestClusterUID,
	}}
	r.CAPIMachine = &clusterv1.Machine{ObjectMeta: metav1.ObjectMeta{
		OwnerReferences: []metav1.OwnerReference{{
			Kind: "MachineSet", Name: affinityTestMachineSet, UID: affinityTestMachineUID,
		}},
	}}
	return r
}

func affinityTestMachine(ref *corev1.ObjectReference) *infrav1.CloudStackMachine {
	return &infrav1.CloudStackMachine{
		ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: "worker-1"},
		Spec: infrav1.CloudStackMachineSpec{
			Affinity:          infrav1.ProAffinity,
			FailureDomainName: affinityTestClusterName + "-fd-1",
			AffinityGroupRef:  ref,
		},
	}
}

func TestAffinityGroupNameWithoutRefIsGenerated(t *testing.T) {
	machine := affinityTestMachine(nil)
	r := newAffinityTestRunner(t, machine)

	name, err := r.affinityGroupName()
	if err != nil {
		t.Fatalf("affinityGroupName: %v", err)
	}
	generated, err := utils.GenerateAffinityGroupName(*machine, r.CAPIMachine, r.CAPICluster)
	if err != nil {
		t.Fatalf("GenerateAffinityGroupName: %v", err)
	}
	if name != generated {
		t.Fatalf("expected generated name %q, got %q", generated, name)
	}
}

func TestAffinityGroupNameKeepsAStoredReference(t *testing.T) {
	ref := &corev1.ObjectReference{Name: "palette-iso-dyn-0udczba4vn-11111111-ProAffinity", Namespace: "default"}
	machine := affinityTestMachine(ref)
	r := newAffinityTestRunner(t, machine)

	name, err := r.affinityGroupName()
	if err != nil {
		t.Fatalf("affinityGroupName: %v", err)
	}
	if name != ref.Name {
		t.Fatalf("expected stored reference %q, got %q", ref.Name, name)
	}
	if machine.Spec.AffinityGroupRef != ref {
		t.Fatal("stored reference must not be cleared")
	}
}

func TestAffinityGroupNameHealsAnOverLongUnreadyReference(t *testing.T) {
	legacy := overLongAffinityGroupName()
	// Production stores the lowercased affinity group object name in cloudstackAffinityRef.
	refName := strings.ToLower(legacy)
	if len(refName) <= utils.MaxAffinityGroupNameLength {
		t.Fatalf("test name %q must be over the limit", refName)
	}
	deadGroup := &infrav1.CloudStackAffinityGroup{
		ObjectMeta: metav1.ObjectMeta{Name: refName, Namespace: "default"},
		Spec:       infrav1.CloudStackAffinityGroupSpec{Name: refName, Type: "host affinity"},
	}
	machine := affinityTestMachine(&corev1.ObjectReference{Name: refName, Namespace: "default"})
	r := newAffinityTestRunner(t, machine, deadGroup)

	name, err := r.affinityGroupName()
	if err != nil {
		t.Fatalf("affinityGroupName: %v", err)
	}
	if want := utils.BoundAffinityGroupName(refName); name != want {
		t.Fatalf("expected bounded name %q, got %q", want, name)
	}
	fresh, err := utils.GenerateAffinityGroupName(*machine, r.CAPIMachine, r.CAPICluster)
	if err != nil {
		t.Fatalf("GenerateAffinityGroupName: %v", err)
	}
	if name != fresh {
		t.Fatalf("a healed machine must use the same group as a fresh one: healed %q, fresh %q", name, fresh)
	}
	if machine.Spec.AffinityGroupRef != nil {
		t.Fatal("stale reference must be cleared")
	}
	if err := r.K8sClient.Get(context.Background(), client.ObjectKeyFromObject(deadGroup), &infrav1.CloudStackAffinityGroup{}); !apierrors.IsNotFound(err) {
		t.Fatalf("dead affinity group must be deleted, got %v", err)
	}
}

func TestAffinityGroupNameKeepsAnOverLongReadyReference(t *testing.T) {
	refName := strings.ToLower(overLongAffinityGroupName())
	group := &infrav1.CloudStackAffinityGroup{
		ObjectMeta: metav1.ObjectMeta{Name: refName, Namespace: "default"},
		Spec:       infrav1.CloudStackAffinityGroupSpec{Name: refName, Type: "host affinity", ID: "9999"},
		Status:     infrav1.CloudStackAffinityGroupStatus{Ready: true},
	}
	machine := affinityTestMachine(&corev1.ObjectReference{Name: refName, Namespace: "default"})
	r := newAffinityTestRunner(t, machine, group)

	got, err := r.affinityGroupName()
	if err != nil {
		t.Fatalf("affinityGroupName: %v", err)
	}
	if got != refName {
		t.Fatalf("a ready group must keep its name, got %q", got)
	}
	if err := r.K8sClient.Get(context.Background(), client.ObjectKeyFromObject(group), &infrav1.CloudStackAffinityGroup{}); err != nil {
		t.Fatalf("a ready group must not be deleted: %v", err)
	}
}

func TestAffinityGroupNameKeepsAReferenceWithAnIDThatIsNotReadyYet(t *testing.T) {
	refName := strings.ToLower(overLongAffinityGroupName())
	group := &infrav1.CloudStackAffinityGroup{
		ObjectMeta: metav1.ObjectMeta{Name: refName, Namespace: "default"},
		Spec:       infrav1.CloudStackAffinityGroupSpec{Name: refName, Type: "host affinity", ID: "9999"},
	}
	machine := affinityTestMachine(&corev1.ObjectReference{Name: refName, Namespace: "default"})
	r := newAffinityTestRunner(t, machine, group)

	got, err := r.affinityGroupName()
	if err != nil {
		t.Fatalf("affinityGroupName: %v", err)
	}
	if got != refName {
		t.Fatalf("a group that exists in CloudStack must keep its name, got %q", got)
	}
	if err := r.K8sClient.Get(context.Background(), client.ObjectKeyFromObject(group), &infrav1.CloudStackAffinityGroup{}); err != nil {
		t.Fatalf("a group that exists in CloudStack must not be deleted: %v", err)
	}
}
