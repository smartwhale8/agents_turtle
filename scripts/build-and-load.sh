#!/usr/bin/env bash
# Build the mTLS demo images and load them into the kind cluster.
#
# Usage:   ./scripts/build-and-load.sh
# Prereqs: Docker running, kind cluster 'spire-demo' already created
#          (see demo/RUNBOOK.md Step 1).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLUSTER_NAME="${CLUSTER_NAME:-spire-demo}"
IMAGE_TAG="${IMAGE_TAG:-agents-turtle-mtls:latest}"

SERVER_IMAGE="agents-turtle-mtls-server:latest"
CLIENT_IMAGE="agents-turtle-mtls-client:latest"

echo "==> building server image ($SERVER_IMAGE)"
docker build \
  -f "$REPO_ROOT/code/mtls/server/Dockerfile" \
  -t "$SERVER_IMAGE" \
  "$REPO_ROOT/code/mtls"

echo "==> building client image ($CLIENT_IMAGE)"
docker build \
  -f "$REPO_ROOT/code/mtls/client/Dockerfile" \
  -t "$CLIENT_IMAGE" \
  "$REPO_ROOT/code/mtls"

echo "==> loading images into kind cluster '$CLUSTER_NAME'"
kind load docker-image "$SERVER_IMAGE" --name "$CLUSTER_NAME"
kind load docker-image "$CLIENT_IMAGE" --name "$CLUSTER_NAME"

echo "==> done. images available inside the cluster:"
echo "    $SERVER_IMAGE"
echo "    $CLIENT_IMAGE"
