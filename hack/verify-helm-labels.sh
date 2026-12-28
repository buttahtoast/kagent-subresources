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
# does) and fail if any Kubernetes label value is invalid.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHART="${CHART:-$ROOT/charts/kagent-subresources}"
WORKDIR="$(mktemp -d)"
trap 'rm -rf "$WORKDIR"' EXIT

# Flux appends +<digest> to .Chart.Version. Kubernetes rejects '+' in labels.
FLUX_VERSION="0.2.0+2bbd3dbbec4b"
# Long enough that "<chart-name>-<version>" exceeds the 63-character label limit.
LONG_VERSION="0.2.0-very-long-prerelease-metadata-for-truncation-check+deadbeefcafe"

render_and_check() {
  local version="$1"
  local release="$2"
  shift 2
  local pkgdir="$WORKDIR/pkg-${release}"
  local rendered="$WORKDIR/${release}.yaml"
  mkdir -p "$pkgdir"
  helm package "$CHART" --version "$version" --destination "$pkgdir" >/dev/null
  helm template "$release" "$pkgdir"/kagent-subresources-*.tgz "$@" >"$rendered"
  python3 - "$rendered" <<'PY'
import re
import sys

path = sys.argv[1]
# Kubernetes label values: empty, or <=63 chars of [A-Za-z0-9._-], starting
# and ending with an alphanumeric character.
label_value = re.compile(r"^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$")
docs = open(path, encoding="utf-8").read().split("\n---")
errors = []
chart_labels = 0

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
        stripped = line.lstrip(" ")
        indent = len(line) - len(stripped)
        if stripped in ("labels:", "matchLabels:"):
            field = stripped[:-1]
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
if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"ok: {path} ({chart_labels} helm.sh/chart labels)")
PY
}

render_and_check "$FLUX_VERSION" flux-labels
render_and_check "$FLUX_VERSION" flux-labels-trusted \
  --set kagent.authMode=trusted-proxy \
  --set tls.certManager.enabled=true \
  --set tls.certManager.issuerRef.name=selfsigned \
  --set tls.certManager.issuerRef.kind=ClusterIssuer
render_and_check "$LONG_VERSION" long-labels

echo "all rendered label values are valid Kubernetes labels"
