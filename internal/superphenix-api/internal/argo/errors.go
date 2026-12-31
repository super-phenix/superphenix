package argo

import "errors"

// ErrGitopsManaged is returned when a mutation targets a resource whose
// lifecycle belongs to its GitOps repository rather than to the API.
var ErrGitopsManaged = errors.New("cannot update gitops resources")

// ErrAppChanged is returned when the source of an Application is no longer the
// one the update was computed from.
var ErrAppChanged = errors.New("the resource was changed by another update, reload it and retry")
