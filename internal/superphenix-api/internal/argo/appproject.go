package argo

import (
	"context"
	"fmt"

	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	"github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// ensureProject creates the namespace and the AppProject of a project, where its Applications
// live, or reconciles the spec of an existing AppProject.
func (c *Client) ensureProject(ctx context.Context, orgaId, projectId string) error {
	if err := c.ensureNamespace(ctx, orgaId, projectId); err != nil {
		return err
	}
	return c.ensureAppProject(ctx, orgaId, projectId)
}

// ensureAppProject creates the project's AppProject, or reconciles the spec of an existing one.
// The operator creates the same AppProject for its Projects: both use the definition of
// pkg/superphenix-id.
func (c *Client) ensureAppProject(ctx context.Context, orgaId, projectId string) error {
	log := logger.GetLogger(ctx)
	name := spxId.AppProjectName(projectId)

	appProject := &v1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{
			Name:       name,
			Namespace:  c.opts.AppProjectNamespace,
			Labels:     spxId.AppProjectLabels(orgaId, projectId),
			Finalizers: []string{"resources-finalizer.argocd.argoproj.io"},
		},
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(spxId.AppProjectSpec(projectId), &appProject.Spec); err != nil {
		return fmt.Errorf("invalid AppProject spec: %w", err)
	}

	if _, err := c.apps.AppProjects(c.opts.AppProjectNamespace).Create(ctx, appProject, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			log.Info().Str("appProject", name).Msg("app project already exists")
			return c.updateAppProject(ctx, appProject)
		}

		log.Err(err).Str("appProject", name).Msg("Error creating app project")
		return err
	}

	return nil
}

func (c *Client) updateAppProject(ctx context.Context, appProject *v1alpha1.AppProject) error {
	log := logger.GetLogger(ctx)

	project, err := c.apps.AppProjects(c.opts.AppProjectNamespace).Get(ctx, appProject.Name, metav1.GetOptions{})
	if err != nil {
		log.Err(err).Str("name", appProject.Name).Msg("Error getting app project")
		return err
	}

	project.Spec.SourceNamespaces = appProject.Spec.SourceNamespaces
	project.Spec.SourceRepos = appProject.Spec.SourceRepos
	project.Spec.ClusterResourceWhitelist = appProject.Spec.ClusterResourceWhitelist
	project.Spec.Description = appProject.Spec.Description
	project.Spec.Destinations = appProject.Spec.Destinations

	if _, err := c.apps.AppProjects(c.opts.AppProjectNamespace).Update(ctx, project, metav1.UpdateOptions{}); err != nil {
		log.Warn().Err(err).Str("name", appProject.Name).Msg("failed to update app project")
		return err
	}
	return nil
}
