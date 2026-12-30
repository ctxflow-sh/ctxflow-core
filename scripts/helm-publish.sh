#!/usr/bin/env bash
# Publishes the Helm chart of deploy/helm/ctxflow as oci://ghcr.io/ctxflow-sh/charts/ctxflow with <version> as its
# version and appVersion, and its Artifact Hub repository metadata (tag `artifacthub.io`). <version> is a core release
# whose image exists. A published chart version is never replaced. Needs helm and oras on PATH, logged in to ghcr.io
# with permission to write packages. The release workflow runs it.
set -euo pipefail

version="${1:?usage: helm-publish.sh <version>}"
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
chart="$root/deploy/helm/ctxflow"
image=ghcr.io/ctxflow-sh/ctxflow-core
charts=ghcr.io/ctxflow-sh/charts
repository="$charts/ctxflow"

number='(0|[1-9][0-9]*)'
if ! [[ $version =~ ^$number\.$number\.$number$ ]]; then
  echo "helm-publish.sh: version $version is not X.Y.Z" >&2
  exit 1
fi

for tool in helm oras; do
  command -v "$tool" > /dev/null || { echo "helm-publish.sh: $tool is required and not on PATH" >&2; exit 1; }
done

if ! output=$(oras manifest fetch --descriptor "$image:$version" 2>&1); then
  printf 'helm-publish.sh: no image %s:%s\n%s\n' "$image" "$version" "$output" >&2
  exit 1
fi

# The metadata goes first: it creates the repository, and ghcr.io answers "denied", not "not found", for a repository
# that does not exist. It is the same for every version, so pushing it again is harmless.
(cd "$chart" && oras push "$repository:artifacthub.io" \
  --config /dev/null:application/vnd.cncf.artifacthub.config.v1+yaml \
  artifacthub-repo.yml:application/vnd.cncf.artifacthub.repository-metadata.layer.v1.yaml)

# Only "not found" lets the publication go on: any other error could hide a published version.
if output=$(oras manifest fetch --descriptor "$repository:$version" 2>&1); then
  echo "helm-publish.sh: chart $repository:$version already exists" >&2
  exit 1
elif [[ $output != *": not found"* ]]; then
  printf 'helm-publish.sh: cannot check whether %s:%s exists\n%s\n' "$repository" "$version" "$output" >&2
  exit 1
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cp -R "$chart" "$work/chart"
sed -i "s|$image:0\.0\.0-dev|$image:$version|" "$work/chart/Chart.yaml"
helm package "$work/chart" --version "$version" --app-version "$version" --destination "$work"

helm push "$work/ctxflow-$version.tgz" "oci://$charts"
