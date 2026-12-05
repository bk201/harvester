package scaleavailable

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"

	"github.com/harvester/harvester/pkg/generated/clientset/versioned/fake"
	"github.com/harvester/harvester/pkg/util"
	"github.com/harvester/harvester/pkg/util/fakeclients"
)

const (
	testNamespace  = "harvester-system"
	testDeployment = "harvester"
)

func newNode(name string, labels map[string]string) *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func newNodes(count int) []*corev1.Node {
	nodes := make([]*corev1.Node, 0, count)
	for i := range count {
		nodes = append(nodes, newNode(fmt.Sprintf("node%d", i+1), nil))
	}
	return nodes
}

func newDeployment(annotations, nodeSelector map[string]string, replicas *int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:        testDeployment,
			Namespace:   testNamespace,
			Annotations: annotations,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: replicas,
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{NodeSelector: nodeSelector},
			},
		},
	}
}

func scaleAvailable(value string) map[string]string {
	return map[string]string{util.AnnotationScaleAvailable: value}
}

func TestOnChange(t *testing.T) {
	tests := []struct {
		name         string
		deployment   *appsv1.Deployment
		nodes        []*corev1.Node
		wantReplicas *int32
		wantUpdate   bool
	}{
		{
			name:         "no annotation",
			deployment:   newDeployment(nil, nil, ptr.To[int32](1)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
		},
		{
			name:         "empty annotation value",
			deployment:   newDeployment(scaleAvailable(""), nil, ptr.To[int32](1)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
		},
		{
			name: "only the Rancher annotation",
			deployment: newDeployment(map[string]string{
				"management.cattle.io/scale-available": "3",
			}, nil, ptr.To[int32](1)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
		},
		{
			name:         "non-numeric value",
			deployment:   newDeployment(scaleAvailable("three"), nil, ptr.To[int32](1)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
		},
		{
			name:         "negative value",
			deployment:   newDeployment(scaleAvailable("-2"), nil, ptr.To[int32](1)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
		},
		{
			name:         "value equals node count",
			deployment:   newDeployment(scaleAvailable("3"), nil, ptr.To[int32](1)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](3),
			wantUpdate:   true,
		},
		{
			name:         "replicas unset defaults are replaced",
			deployment:   newDeployment(scaleAvailable("3"), nil, nil),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](3),
			wantUpdate:   true,
		},
		{
			name:         "capped at node count",
			deployment:   newDeployment(scaleAvailable("3"), nil, ptr.To[int32](3)),
			nodes:        newNodes(2),
			wantReplicas: ptr.To[int32](2),
			wantUpdate:   true,
		},
		{
			name:         "more nodes than requested",
			deployment:   newDeployment(scaleAvailable("3"), nil, ptr.To[int32](1)),
			nodes:        newNodes(5),
			wantReplicas: ptr.To[int32](3),
			wantUpdate:   true,
		},
		{
			name:         "zero value scales to one",
			deployment:   newDeployment(scaleAvailable("0"), nil, ptr.To[int32](3)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
			wantUpdate:   true,
		},
		{
			name: "no matching nodes scales to one",
			deployment: newDeployment(scaleAvailable("3"),
				map[string]string{"example.com/role": "infra"}, ptr.To[int32](3)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](1),
			wantUpdate:   true,
		},
		{
			name: "nodeSelector limits counted nodes",
			deployment: newDeployment(scaleAvailable("3"),
				map[string]string{"example.com/role": "infra"}, ptr.To[int32](1)),
			nodes: []*corev1.Node{
				newNode("node1", map[string]string{"example.com/role": "infra"}),
				newNode("node2", map[string]string{"example.com/role": "infra"}),
				newNode("node3", nil),
			},
			wantReplicas: ptr.To[int32](2),
			wantUpdate:   true,
		},
		{
			name:         "already at target",
			deployment:   newDeployment(scaleAvailable("3"), nil, ptr.To[int32](3)),
			nodes:        newNodes(3),
			wantReplicas: ptr.To[int32](3),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			objs := []runtime.Object{tc.deployment}
			for _, n := range tc.nodes {
				objs = append(objs, n)
			}
			clientset := fake.NewSimpleClientset(objs...)

			h := &handler{
				nodeCache:   fakeclients.NodeCache(clientset.CoreV1().Nodes),
				deployments: fakeclients.DeploymentClient(clientset.AppsV1().Deployments),
			}

			clientset.ClearActions()
			_, err := h.OnChange(testNamespace+"/"+testDeployment, tc.deployment)
			require.NoError(t, err)

			updated := false
			for _, action := range clientset.Actions() {
				if action.Matches("update", "deployments") {
					updated = true
				}
			}
			assert.Equal(t, tc.wantUpdate, updated, "update call")

			got, err := clientset.AppsV1().Deployments(testNamespace).Get(context.TODO(), testDeployment, metav1.GetOptions{})
			require.NoError(t, err)
			assert.Equal(t, tc.wantReplicas, got.Spec.Replicas)
		})
	}
}

func TestOnChangeIgnoresNilAndDeleting(t *testing.T) {
	clientset := fake.NewSimpleClientset()
	clientset.PrependReactor("*", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		t.Fatalf("unexpected API call: %v", action)
		return true, nil, nil
	})
	h := &handler{
		nodeCache:   fakeclients.NodeCache(clientset.CoreV1().Nodes),
		deployments: fakeclients.DeploymentClient(clientset.AppsV1().Deployments),
	}

	_, err := h.OnChange("", nil)
	require.NoError(t, err)

	deleting := newDeployment(scaleAvailable("3"), nil, ptr.To[int32](1))
	deleting.DeletionTimestamp = ptr.To(metav1.Now())
	_, err = h.OnChange(testNamespace+"/"+testDeployment, deleting)
	require.NoError(t, err)
}

func TestDesiredReplicas(t *testing.T) {
	tests := []struct {
		wanted, nodes int
		want          int32
	}{
		{wanted: 3, nodes: 3, want: 3},
		{wanted: 3, nodes: 1, want: 1},
		{wanted: 2, nodes: 5, want: 2},
		{wanted: 0, nodes: 3, want: 1},
		{wanted: 3, nodes: 0, want: 1},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, desiredReplicas(tc.wanted, tc.nodes), "wanted=%d nodes=%d", tc.wanted, tc.nodes)
	}
}
