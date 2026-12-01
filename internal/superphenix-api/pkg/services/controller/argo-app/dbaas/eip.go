package dbaas

import (
	spxId "github.com/super-phenix/superphenix/pkg/superphenix-id"

	"github.com/google/uuid"
)

// EipName returns the name of a database's EIP.
func EipName(effectiveId string) string {
	return eipNamePrefix + effectiveId
}

// effectiveID computes a resource effective ID like the uuidv5 Argo plugin.
func effectiveID(projectId, localId string) (string, error) {
	ns, err := uuid.Parse(projectId)
	if err != nil {
		return "", err
	}
	return spxId.ToSPXID(uuid.NewSHA1(ns, []byte(localId)).String()), nil
}
