# Build the manager binary
FROM golang:1.25 AS builder
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /workspace

# Module definitions only, so the dependency layer is not invalidated by source changes.
COPY go.work* go.mod* go.sum* ./
COPY internal/superphenix-api/go.mod* internal/superphenix-api/go.sum* ./internal/superphenix-api/
COPY internal/superphenix-controller/go.mod* internal/superphenix-controller/go.sum* ./internal/superphenix-controller/
COPY pkg/chi-helper/go.mod* pkg/chi-helper/go.sum* ./pkg/chi-helper/
COPY pkg/permify-wrapper/go.mod* pkg/permify-wrapper/go.sum* ./pkg/permify-wrapper/
COPY pkg/superphenix-admin-client/go.mod* pkg/superphenix-admin-client/go.sum* ./pkg/superphenix-admin-client/
COPY pkg/superphenix-id/go.mod* pkg/superphenix-id/go.sum* ./pkg/superphenix-id/
COPY pkg/utils/go.mod* pkg/utils/go.sum* ./pkg/utils/
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Only the sources the operator is built from (see Dockerfile.dockerignore).
COPY api/operator ./api/operator
COPY cmd/superphenix-operator ./cmd/superphenix-operator
COPY internal/superphenix-operator ./internal/superphenix-operator
COPY pkg/argocd ./pkg/argocd
COPY pkg/superphenix-admin-client ./pkg/superphenix-admin-client
COPY pkg/superphenix-id ./pkg/superphenix-id
COPY pkg/utils ./pkg/utils

# GOARCH has no fixed default so the binary matches the requested platform (TARGETARCH),
# falling back to amd64 for builders that do not set it.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH:-amd64} \
    go build -trimpath \
      -ldflags "-s -w -X 'github.com/super-phenix/superphenix/internal/superphenix-operator/version.OperatorVersion=${VERSION}'" \
      -o /out/manager ./cmd/superphenix-operator

# Distroless static: no shell, no package manager, runs as non-root.
FROM gcr.io/distroless/static:nonroot
COPY --from=builder /out/manager /manager
USER 65532:65532
ENTRYPOINT ["/manager"]
