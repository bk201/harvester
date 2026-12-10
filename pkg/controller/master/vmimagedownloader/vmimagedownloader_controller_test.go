package vmimagedownloader

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"

	harvesterv1 "github.com/harvester/harvester/pkg/apis/harvesterhci.io/v1beta1"
)

func TestGetClusterRepoImage(t *testing.T) {
	tests := []struct {
		name         string
		image        string
		noDeployment bool
		noContainers bool
		wantErr      bool
	}{
		{name: "rancher repository", image: "rancher/harvester-cluster-repo:v1.9.1"},
		{name: "harvester repository", image: "harvester/harvester-cluster-repo:v1.9.1"},
		{name: "registry prefix", image: "registry.example.com:5000/harvester/harvester-cluster-repo:v1.9.1"},
		{name: "deployment missing", noDeployment: true, wantErr: true},
		{name: "no containers", noContainers: true, wantErr: true},
		{name: "empty image", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var objs []runtime.Object
			if !tc.noDeployment {
				deploy := &appsv1.Deployment{
					ObjectMeta: metav1.ObjectMeta{Name: clusterRepoDeployment, Namespace: clusterRepoNamespace},
				}
				if !tc.noContainers {
					deploy.Spec.Template.Spec.Containers = []corev1.Container{{Name: "httpd", Image: tc.image}}
				}
				objs = append(objs, deploy)
			}
			h := &vmImageDownloaderHandler{clientSet: kubefake.NewSimpleClientset(objs...)}

			got, err := h.getClusterRepoImage()
			if tc.wantErr {
				assert.Error(t, err)
				assert.Empty(t, got)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tc.image, got)
		})
	}
}

func TestReconcileErrorStatus(t *testing.T) {
	downloader := &harvesterv1.VirtualMachineImageDownloader{
		ObjectMeta: metav1.ObjectMeta{Name: "image-a", Namespace: "default"},
	}
	errA := errors.New("failed to get deployment cattle-system/harvester-cluster-repo: not found")

	updated := reconcileErrorStatus(downloader, errA)
	require.NotNil(t, updated)
	assert.Empty(t, downloader.Status.Conditions, "the original must not be modified")
	assert.Equal(t, harvesterv1.ImageDownloaderStatusProgressing, updated.Status.Status)
	require.Len(t, updated.Status.Conditions, 1)
	cond := updated.Status.Conditions[0]
	assert.Equal(t, harvesterv1.DownloaderCondsReconciling, cond.Type)
	assert.Equal(t, corev1.ConditionFalse, cond.Status)
	assert.Equal(t, errA.Error(), cond.Message)

	assert.Nil(t, reconcileErrorStatus(updated, errA), "the same error must not update the status again")

	errB := errors.New("deployment cattle-system/harvester-cluster-repo has no container image")
	again := reconcileErrorStatus(updated, errB)
	require.NotNil(t, again)
	require.Len(t, again.Status.Conditions, 1)
	assert.Equal(t, errB.Error(), again.Status.Conditions[0].Message)
}
