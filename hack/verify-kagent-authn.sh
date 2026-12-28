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

# Verify that a JWT minted by this module is accepted by kagent's real
# ProxyAuthenticator. The authenticator lives in an internal package, so the
# check compiles a tiny program inside a kagent checkout.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KAGENT_SRC="${KAGENT_SRC:-}"
KAGENT_REF="${KAGENT_REF:-v1.1.1}"

if [[ -z "$KAGENT_SRC" ]]; then
  KAGENT_SRC="$(mktemp -d)/kagent"
  git clone --depth 1 --branch "$KAGENT_REF" https://github.com/kagent-dev/kagent.git "$KAGENT_SRC"
fi

TOKEN="$(
  cd "$ROOT"
  go run ./hack/mint-upstream-jwt --user alice@example.com --claim email --groups devs
)"

CHECK_DIR="$KAGENT_SRC/go/core/internal/httpserver/auth/subresourcescheck"
mkdir -p "$CHECK_DIR"
cat > "$CHECK_DIR/main.go" <<'EOF'
package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	authimpl "github.com/kagent-dev/kagent/go/core/internal/httpserver/auth"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <claim> <token>\n", os.Args[0])
		os.Exit(2)
	}
	session, err := authimpl.NewProxyAuthenticator(os.Args[1]).Authenticate(
		context.Background(), http.Header{"Authorization": {"Bearer " + os.Args[2]}}, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "authenticate: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(session.Principal().ID)
}
EOF

(
  cd "$KAGENT_SRC/go"
  go run ./core/internal/httpserver/auth/subresourcescheck email "$TOKEN"
)
echo "kagent ${KAGENT_REF} ProxyAuthenticator accepted the minted JWT"
