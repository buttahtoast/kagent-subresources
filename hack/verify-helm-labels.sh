#!/usr/bin/env bash
# Copyright 2026.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# Render the chart with a semver build-metadata suffix (as Flux OCIRepository
# does) and fail if any Kubernetes label value is invalid or if the default
# image tag still contains that metadata.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHART="${CHART:-$ROOT/charts/kagent-subresources}"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

# Flux appends +<digest> to .Chart.Version. Kubernetes rejects '+' in labels,
# and OCI image tags cannot contain '+'.
FLUX_VERSION="0.2.1+232d2540fba2"
# Long enough that "<chart-name>-<version>" exceeds the 63-character label limit.
LONG_VERSION="0.2.0-very-long-prerelease-metadata-for-truncation-check+deadbeefcafe"
# Prerelease must stay on the default image tag; only '+' metadata is stripped.
PRERELEASE_VERSION="0.2.1-rc.1+deadbeef"

render_and_check() {
  local version="$1"
  local release="$2"
  local expected_tag="$3"
  shift 3
  local pkgdir="$WORKDIR/pkg-${release}"
  local rendered="$WORKDIR/${release}.yaml"
  mkdir -p "$pkgdir"
  helm package "$CHART" --version "$version" --destination "$pkgdir" >/dev/null
  helm template "$release" "$pkgdir"/kagent-subresources-*.tgz "$@" >"$rendered"
  python3 - "$rendered" "$expected_tag" <<'PY'
import re
import sys

path, expected_tag = sys.argv[1], sys.argv[2]
# Kubernetes label values: empty, or <=63 chars of [A-Za-z0-9._-], starting
# and ending with an alphanumeric character.
label_value = re.compile(r"^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$")
# OCI distribution tag: [a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}
oci_tag = re.compile(r"^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$")
docs = open(path, encoding="utf-8").read().split("\n---")
errors = []
chart_labels = 0
images = []

def unquote(value: str) -> str:
    value = value.strip()
    if len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"'):
        return value[1:-1]
    return value

for doc in docs:
    lines = doc.splitlines()
    kind = name = None
    i = 0
    while i < len(lines):
        line = lines[i]
        if line.startswith("kind:"):
            kind = line.split(":", 1)[1].strip()
        elif line.startswith("  name:") and name is None:
            name = unquote(line.split(":", 1)[1])
        stripped = line.strip()
        if stripped.startswith("image:"):
            images.append(unquote(stripped.split(":", 1)[1]))
        indent = len(line) - len(line.lstrip(" "))
        field_name = line.lstrip(" ")
        if field_name in ("labels:", "matchLabels:"):
            field = field_name[:-1]
            i += 1
            while i < len(lines):
                child = lines[i]
                if not child.strip() or child.strip().startswith("#"):
                    i += 1
                    continue
                child_indent = len(child) - len(child.lstrip(" "))
                if child_indent <= indent:
                    break
                if ":" in child:
                    key, raw = child.strip().split(":", 1)
                    value = unquote(raw)
                    if key == "helm.sh/chart":
                        chart_labels += 1
                    if len(value) > 63 or not label_value.match(value):
                        errors.append(
                            f"{kind or '?'}/{name or '?'} {field}.{key}={value!r} "
                            "is not a valid Kubernetes label value"
                        )
                i += 1
            continue
        i += 1

if chart_labels == 0:
    errors.append("rendered manifests did not include helm.sh/chart")
if not images:
    errors.append("rendered manifests did not include a container image")
for image in images:
    if ":" not in image.rsplit("/", 1)[-1]:
        errors.append(f"image {image!r} is missing a tag")
        continue
    tag = image.rsplit(":", 1)[-1]
    if "+" in tag or not oci_tag.match(tag):
        errors.append(f"image tag {tag!r} is not a valid OCI image tag")
    if expected_tag and tag != expected_tag:
        errors.append(f"image tag {tag!r} != expected {expected_tag!r}")
if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"ok: {path} ({chart_labels} helm.sh/chart labels, image tag {images[0].rsplit(':', 1)[-1]})")
PY
}

base_tag() {
  local version="$1"
  printf '%s\n' "${version%%+*}"
}

render_and_check "$FLUX_VERSION" flux-labels "$(base_tag "$FLUX_VERSION")"
render_and_check "$FLUX_VERSION" flux-labels-trusted "$(base_tag "$FLUX_VERSION")" \
  --set kagent.authMode=trusted-proxy \
  --set tls.certManager.enabled=true \
  --set tls.certManager.issuerRef.name=selfsigned \
  --set tls.certManager.issuerRef.kind=ClusterIssuer
render_and_check "$LONG_VERSION" long-labels "$(base_tag "$LONG_VERSION")"
render_and_check "$PRERELEASE_VERSION" prerelease-labels "$(base_tag "$PRERELEASE_VERSION")"
render_and_check "$FLUX_VERSION" explicit-tag "custom-tag" --set image.tag=custom-tag

echo "all rendered label values and default image tags are valid"
