package argo

import (
	"context"
	"fmt"

	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	"github.com/argoproj/argo-cd/v3/pkg/apis/application/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// AppProjectName returns the name of a project's AppProject.
func AppProjectName(projectId string) string {
	return fmt.Sprintf("spx-%s", projectId)
}

// EnsureProject creates the namespace and the AppProject of a project, where its Applications
// live, or reconciles the spec of an existing AppProject.
func (c *Client) EnsureProject(ctx context.Context, orgaId, projectId string) error {
	if err := c.ensureNamespace(ctx, orgaId, projectId); err != nil {
		return err
	}
	return c.ensureAppProject(ctx, orgaId, projectId)
}

// ensureAppProject creates the project's AppProject, or reconciles the spec of an
// existing one so a prefix/destination change is picked up.
func (c *Client) ensureAppProject(ctx context.Context, orgaId, projectId string) error {
	log := logger.GetLogger(ctx)
	namespace := c.Namespace(projectId)
	// NOTE: the name uses a literal "spx-" prefix while the namespace follows the
	// configured spxPrefix. Deriving it from the prefix would rename every
	// AppProject in a deployment that overrides spxPrefix, orphaning the old one.
	name := AppProjectName(projectId)

	m := spxId.Metadata{
		OrgId:     orgaId,
		ProjectId: projectId,
	}

	appProject := &v1alpha1.AppProject{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: c.opts.AppProjectNamespace,
			Labels:    m.GetLabels(),
			Finalizers: []string{
				"resources-finalizer.argocd.argoproj.io",
			},
		},
		Spec: v1alpha1.AppProjectSpec{
			// Only Applications deployed in this namespace can use this Project
			SourceNamespaces:         []string{name},
			SourceRepos:              []string{"*"},
			ClusterResourceWhitelist: []metav1.GroupKind{{Group: "*", Kind: "*"}},
			Description:              fmt.Sprintf("Project to deploy Superphénix resources in project spx-%s", projectId),
			//  Only permit applications to deploy to Superphenix clusters in their project namespace
			Destinations: []v1alpha1.ApplicationDestination{
				{Name: "*", Namespace: namespace},
				{Name: "*", Namespace: "velero-system"},
			},
		},
	}

	if _, err := c.apps.AppProjects(c.opts.AppProjectNamespace).Create(ctx, appProject, metav1.CreateOptions{}); err != nil {
		if apierrors.IsAlreadyExists(err) {
			log.Info().Str("namespace", namespace).Msg("app project already exists")
			return c.updateAppProject(ctx, appProject)
		}

		log.Err(err).Str("namespace", namespace).Msg("Error creating app project")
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
