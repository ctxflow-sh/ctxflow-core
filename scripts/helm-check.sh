#!/usr/bin/env bash
# Static checks of the Helm chart in deploy/helm/ctxflow (no cluster): `helm lint`, `helm template` of each value set
# in its ci/ folder validated by kubeconform, and the render failures for a missing required value. Needs helm and
# kubeconform on PATH; kubeconform downloads the Kubernetes schemas. CI runs the same script.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
chart="$root/deploy/helm/ctxflow"
minimal="$chart/ci/minimal-values.yaml"
# The oldest version the chart supports (kubeVersion in Chart.yaml): pinned schemas, not the moving master.
kube_version=1.31.0

for tool in helm kubeconform; do
  command -v "$tool" > /dev/null || { echo "helm-check.sh: $tool is required and not on PATH" >&2; exit 1; }
done

echo "== lint (minimal values)"
helm lint "$chart" --values "$minimal"

for values in "$chart"/ci/*-values.yaml; do
  echo "== template and kubeconform: ${values##*/}"
  helm template ctxflow "$chart" --values "$values" | kubeconform -strict -summary -kubernetes-version "$kube_version"
done

# Each required value, emptied over the minimal set, must stop the render with an error that names it.
for name in baseUrl database.host secrets.authSecret secrets.dbAdminPassword secrets.dbOwnerPassword secrets.dbAppPassword; do
  echo "== render must fail without $name"
  if output=$(helm template ctxflow "$chart" --values "$minimal" --set-string "$name=" 2>&1); then
    echo "helm-check.sh: the chart rendered with an empty $name" >&2
    exit 1
  fi
  if ! grep -qF -- "$name" <<< "$output"; then
    printf 'helm-check.sh: the render error does not name %s:\n%s\n' "$name" "$output" >&2
    exit 1
  fi
done

echo "helm-check.sh: all checks passed"
