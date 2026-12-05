// Package scaleavailable scales Deployments that carry the
// harvesterhci.io/scale-available annotation to the number of nodes that
// can host them.
//
// It takes over the job of Rancher's management.cattle.io/scale-available
// controller for Harvester workloads, so they no longer depend on the
// embedded Rancher. The rule deliberately mirrors Rancher's:
//
//	replicas = max(1, min(annotation, nodes matching the pod's nodeSelector))
//
// Required node affinity, taints, node readiness and witness nodes are not
// considered, so moving a Deployment from the Rancher annotation to this one
// does not change its replica count.
package scaleavailable

import (
	"context"
	"strconv"

	ctlappsv1 "github.com/rancher/wrangler/v3/pkg/generated/controllers/apps/v1"
	ctlcorev1 "github.com/rancher/wrangler/v3/pkg/generated/controllers/core/v1"
	"github.com/rancher/wrangler/v3/pkg/relatedresource"
	"github.com/sirupsen/logrus"
	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/harvester/harvester/pkg/config"
	"github.com/harvester/harvester/pkg/util"
)

const (
	controllerName        = "harvester-scale-available"
	nodeWatcherName       = "harvester-scale-available-node-trigger"
	byScaleAvailableIndex = "harvesterhci.io/deployment-by-scale-available"
)

type handler struct {
	nodeCache   ctlcorev1.NodeCache
	deployments ctlappsv1.DeploymentClient
}

func Register(ctx context.Context, management *config.Management, _ config.Options) error {
	deployments := management.AppsFactory.Apps().V1().Deployment()
	nodes := management.CoreFactory.Core().V1().Node()

	h := &handler{
		nodeCache:   nodes.Cache(),
		deployments: deployments,
	}

	deploymentCache := deployments.Cache()
	deploymentCache.AddIndexer(byScaleAvailableIndex, func(obj *appsv1.Deployment) ([]string, error) {
		if obj.Annotations[util.AnnotationScaleAvailable] != "" {
			return []string{util.AnnotationScaleAvailable}, nil
		}
		return nil, nil
	})

	deployments.OnChange(ctx, controllerName, h.OnChange)

	// Any node change can change the number of nodes a Deployment fits on,
	// so re-queue every annotated Deployment.
	relatedresource.Watch(ctx, nodeWatcherName, func(_, _ string, _ runtime.Object) ([]relatedresource.Key, error) {
		annotated, err := deploymentCache.GetByIndex(byScaleAvailableIndex, util.AnnotationScaleAvailable)
		if err != nil {
			return nil, err
		}
		keys := make([]relatedresource.Key, 0, len(annotated))
		for _, d := range annotated {
			keys = append(keys, relatedresource.Key{Namespace: d.Namespace, Name: d.Name})
		}
		return keys, nil
	}, deployments, nodes)

	return nil
}

func (h *handler) OnChange(_ string, deployment *appsv1.Deployment) (*appsv1.Deployment, error) {
	if deployment == nil || deployment.DeletionTimestamp != nil {
		return deployment, nil
	}

	value := deployment.Annotations[util.AnnotationScaleAvailable]
	if value == "" {
		return deployment, nil
	}

	logger := logrus.WithFields(logrus.Fields{
		"namespace":  deployment.Namespace,
		"name":       deployment.Name,
		"kind":       "Deployment",
		"annotation": util.AnnotationScaleAvailable,
		"value":      value,
	})

	// Retrying will not fix a bad value; wait for the annotation to change.
	wanted, err := strconv.Atoi(value)
	if err != nil {
		logger.WithError(err).Warn("Ignoring non-numeric scale-available value")
		return deployment, nil
	}
	if wanted < 0 {
		logger.Warn("Ignoring negative scale-available value")
		return deployment, nil
	}

	nodes, err := h.nodeCache.List(labels.SelectorFromSet(deployment.Spec.Template.Spec.NodeSelector))
	if err != nil {
		return deployment, err
	}

	replicas := desiredReplicas(wanted, len(nodes))
	if deployment.Spec.Replicas != nil && *deployment.Spec.Replicas == replicas {
		return deployment, nil
	}

	fields := logrus.Fields{
		"desiredReplicas": replicas,
		"matchingNodes":   len(nodes),
	}
	// The API server defaults spec.replicas, so nil is not expected here.
	if deployment.Spec.Replicas != nil {
		fields["currentReplicas"] = *deployment.Spec.Replicas
	}
	logger.WithFields(fields).Info("Scaling deployment")

	toUpdate := deployment.DeepCopy()
	toUpdate.Spec.Replicas = &replicas
	return h.deployments.Update(toUpdate)
}

// desiredReplicas caps wanted at nodeCount and never returns less than 1.
func desiredReplicas(wanted, nodeCount int) int32 {
	n := max(1, min(wanted, nodeCount))
	return int32(n) // #nosec G115 -- n is at most the node count
}
