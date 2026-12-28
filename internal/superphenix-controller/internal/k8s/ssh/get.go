package ssh

import (
	"context"

	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/models/view"
	"github.com/super-phenix/superphenix/internal/superphenix-controller/internal/utils"
	k8s "github.com/super-phenix/superphenix/internal/superphenix-controller/pkg/config"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func GetSSHKey(ctx context.Context, namespace, name string) (view.SSHView, error) {
	ssh, err := getSecret(ctx, namespace, name)
	if err != nil {
		return view.SSHView{}, err
	}
	return view.SSHToView(*ssh), nil
}

// getSecret returns the Secret of an SSH key of the project.
// Any other Secret of the project, such as database credentials, is reported as not found.
func getSecret(ctx context.Context, namespace, name string) (*v1.Secret, error) {
	log := logger.GetLogger(ctx)
	secret, err := k8s.K8sClient.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		log.Err(err).Str("namespace", namespace).Str("name", name).Msg("Error getting ssh key")
		return nil, err
	}
	if err := utils.CheckProjectLabel(secret, namespace); err != nil {
		log.Warn().Str("namespace", namespace).Str("name", name).Msg("SSH key access denied")
		return nil, err
	}
	if _, ok := secret.Data[sshDataKey]; !ok {
		log.Warn().Str("namespace", namespace).Str("name", name).Msg("Secret is not an SSH key")
		return nil, apierrors.NewNotFound(v1.Resource("secrets"), name)
	}
	return secret, nil
}
