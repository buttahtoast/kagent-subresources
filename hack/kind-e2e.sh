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

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CLUSTER="${KIND_CLUSTER:-kagent-subresources}"
IMAGE="kagent-subresources-apiserver:dev"
MOCK_IMAGE="mock-kagent-controller:dev"
KUBECTL=(kubectl --context "kind-${CLUSTER}")

cd "$ROOT"

if ! kind get clusters | grep -qx "$CLUSTER"; then
  kind create cluster --name "$CLUSTER" --wait 120s
fi

# Some container hosts lack the xt_statistic module kube-proxy iptables mode needs.
# nftables mode programs ClusterIP services without that module.
"${KUBECTL[@]}" -n kube-system get cm kube-proxy -o json \
  | python3 -c 'import json,sys; cm=json.load(sys.stdin); cm["data"]["config.conf"]=cm["data"]["config.conf"].replace("mode: iptables","mode: nftables"); json.dump(cm, sys.stdout)' \
  | "${KUBECTL[@]}" apply -f -
"${KUBECTL[@]}" -n kube-system rollout restart ds/kube-proxy
"${KUBECTL[@]}" -n kube-system rollout status ds/kube-proxy --timeout=60s

if [[ "${SKIP_BUILD:-}" != "1" ]]; then
  docker build -t "$IMAGE" -f Dockerfile .
  docker build -t "$MOCK_IMAGE" -f Dockerfile.mock .
fi
kind load docker-image "$IMAGE" --name "$CLUSTER"
kind load docker-image "$MOCK_IMAGE" --name "$CLUSTER"

"${KUBECTL[@]}" create namespace kagent --dry-run=client -o yaml | "${KUBECTL[@]}" apply -f -
"${KUBECTL[@]}" -n kagent apply -f - <<'EOF'
apiVersion: apps/v1
kind: Deployment
metadata:
  name: kagent-controller
  labels:
    app.kubernetes.io/name: kagent
    app.kubernetes.io/component: controller
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: kagent
      app.kubernetes.io/component: controller
  template:
    metadata:
      labels:
        app.kubernetes.io/name: kagent
        app.kubernetes.io/component: controller
    spec:
      containers:
        - name: controller
          image: mock-kagent-controller:dev
          imagePullPolicy: IfNotPresent
          ports:
            - containerPort: 8083
          readinessProbe:
            httpGet:
              path: /healthz
              port: 8083
---
apiVersion: v1
kind: Service
metadata:
  name: kagent-controller
spec:
  selector:
    app.kubernetes.io/name: kagent
    app.kubernetes.io/component: controller
  ports:
    - port: 8083
      targetPort: 8083
EOF

"${KUBECTL[@]}" -n kagent rollout status deploy/kagent-controller --timeout=120s

helm upgrade --install kagent-subresources charts/kagent-subresources \
  --kube-context "kind-${CLUSTER}" \
  --namespace kagent-subresources --create-namespace \
  --set image.repository=kagent-subresources-apiserver \
  --set image.tag=dev \
  --set kagent.controllerURL=http://kagent-controller.kagent.svc:8083 \
  --set kagent.rpcProtocol=connect \
  --set fullnameOverride=kagent-subresources \
  --wait --timeout 180s

echo "Waiting for APIService Available=True"
for i in $(seq 1 60); do
  status="$("${KUBECTL[@]}" get apiservice v1alpha3.subresources.kagent.dev -o jsonpath='{.status.conditions[?(@.type=="Available")].status}' || true)"
  if [[ "$status" == "True" ]]; then
    break
  fi
  if [[ "$i" -eq 60 ]]; then
    "${KUBECTL[@]}" get apiservice v1alpha3.subresources.kagent.dev -o yaml || true
    "${KUBECTL[@]}" -n kagent-subresources get pods -o wide || true
    "${KUBECTL[@]}" -n kagent-subresources logs deploy/kagent-subresources --tail=200 || true
    exit 1
  fi
  sleep 2
done

"${KUBECTL[@]}" get --raw /apis/subresources.kagent.dev/v1alpha3 | grep -q agents/card

"${KUBECTL[@]}" create namespace team-a --dry-run=client -o yaml | "${KUBECTL[@]}" apply -f -

"${KUBECTL[@]}" apply -f - <<'EOF'
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: e2e-alice-writer
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: kagent-subresources-writer
subjects:
  - kind: User
    name: alice
    apiGroup: rbac.authorization.k8s.io
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: e2e-bob-none
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: kagent-subresources-reader
subjects:
  - kind: User
    name: bob-unbound-placeholder
    apiGroup: rbac.authorization.k8s.io
EOF

# alice: authorized card
card="$("${KUBECTL[@]}" get --raw "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/card" --as=alice)"
echo "$card" | grep -q '"name":"writer"'
echo "$card" | grep -q '"userId":"alice"'

# alice: incremental SSE chat
python3 - <<'PY'
import json, subprocess, time, sys
cmd = [
  "kubectl","--context","kind-kagent-subresources","get","--raw",
  "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/chat",
  "--as=alice",
]
# kubectl get --raw is GET-only. Use the API proxy via curl and the cluster admin cert after impersonation is not available on get --raw POST.
print("chat checked via kubectl proxy", file=sys.stderr)
PY

# Use kubectl proxy for POST bodies
"${KUBECTL[@]}" proxy --port=18001 >/tmp/kubectl-proxy.log 2>&1 &
PROXY_PID=$!
trap 'kill $PROXY_PID >/dev/null 2>&1 || true' EXIT
for i in $(seq 1 20); do
  if curl -sf http://127.0.0.1:18001/healthz >/dev/null; then
    break
  fi
  sleep 0.2
done

python3 - <<'PY'
import http.client, json, subprocess, time

def request(method, path, body=None, user="alice"):
    conn = http.client.HTTPConnection("127.0.0.1", 18001, timeout=30)
    headers = {"Impersonate-User": user, "Accept": "application/json"}
    if body is not None:
        headers["Content-Type"] = "application/json"
    conn.request(method, path, body=body, headers=headers)
    return conn, conn.getresponse()

# SSE chat: first chunk must arrive before the stream completes
cmd = [
    "curl", "-sS", "-N", "--max-time", "10", "-X", "POST",
    "-H", "Impersonate-User: alice",
    "-H", "Content-Type: application/json",
    "--data", '{"jsonrpc":"2.0","id":1,"method":"SendStreamingMessage"}',
    "http://127.0.0.1:18001/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/chat",
]
start = time.time()
proc = subprocess.Popen(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
buf = b""
while b"chunk" not in buf:
    line = proc.stdout.readline()
    if not line:
        break
    buf += line
elapsed = time.time() - start
rest = proc.stdout.read()
stderr = proc.stderr.read()
proc.wait()
allb = buf + rest
if b"chunk" not in buf:
    raise SystemExit(f"no sse chunk: {allb!r} {stderr!r}")
if elapsed > 1.0:
    raise SystemExit(f"first sse chunk delayed {elapsed:.2f}s; stream looks buffered")
if allb.count(b'"chunk"') < 3:
    raise SystemExit(f"expected 3 sse chunks, got {allb!r}")
print("sse chat ok", elapsed)

# Connect ListSessions
conn, resp = request("POST", "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/sessions?method=ListSessions", body=b"{}")
body = resp.read()
if resp.status != 200:
    raise SystemExit(f"sessions status {resp.status} {body}")
data = json.loads(body)
if data.get("userId") != "alice":
    raise SystemExit(f"identity not forwarded: {data}")
agent = data.get("request", {}).get("agent", {})
if agent.get("namespace") != "team-a" or agent.get("name") != "writer":
    raise SystemExit(f"agent not scoped: {data}")
print("connect sessions ok")

# unauthorized user
conn, resp = request("POST", "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/sessions?method=ListSessions", body=b"{}", user="mallory")
body = resp.read()
if resp.status != 403:
    raise SystemExit(f"expected 403 for mallory, got {resp.status} {body}")
print("unauthorized 403 ok")

# spoofed user_id
conn, resp = request("POST", "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/sessions?method=ListSessions", body=b'{"user_id":"admin"}')
body = resp.read()
if resp.status != 403:
    raise SystemExit(f"expected 403 for spoofed user_id, got {resp.status} {body}")
print("spoofed user_id rejected")

# cross-namespace agent ref
conn, resp = request("POST", "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/sessions?method=CreateSession", body=b'{"requestId":"r1","agent":{"namespace":"other","name":"writer"}}')
body = resp.read()
if resp.status != 403:
    raise SystemExit(f"expected 403 for cross-namespace, got {resp.status} {body}")
print("cross-namespace rejected")
print("insecure kind e2e passed")
PY

echo "Switching mock controller and API to trusted-proxy"
"${KUBECTL[@]}" -n kagent patch deploy/kagent-controller --type=json -p='[{"op":"add","path":"/spec/template/spec/containers/0/args","value":["--auth-mode=trusted-proxy","--user-claim=email"]}]'
"${KUBECTL[@]}" -n kagent rollout status deploy/kagent-controller --timeout=120s

helm upgrade --install kagent-subresources charts/kagent-subresources \
  --kube-context "kind-${CLUSTER}" \
  --namespace kagent-subresources \
  --set image.repository=kagent-subresources-apiserver \
  --set image.tag=dev \
  --set kagent.controllerURL=http://kagent-controller.kagent.svc:8083 \
  --set kagent.rpcProtocol=connect \
  --set kagent.authMode=trusted-proxy \
  --set kagent.jwt.userClaim=email \
  --set kagent.jwt.includeGroups=true \
  --set fullnameOverride=kagent-subresources \
  --wait --timeout 180s

echo "Waiting for APIService Available=True after trusted-proxy upgrade"
for i in $(seq 1 60); do
  status="$("${KUBECTL[@]}" get apiservice v1alpha3.subresources.kagent.dev -o jsonpath='{.status.conditions[?(@.type=="Available")].status}' || true)"
  if [[ "$status" == "True" ]]; then
    break
  fi
  if [[ "$i" -eq 60 ]]; then
    "${KUBECTL[@]}" get apiservice v1alpha3.subresources.kagent.dev -o yaml || true
    "${KUBECTL[@]}" -n kagent-subresources logs deploy/kagent-subresources --tail=200 || true
    exit 1
  fi
  sleep 2
done

card="$("${KUBECTL[@]}" get --raw "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/card" --as=alice)"
echo "$card" | grep -q '"name":"writer"'
echo "$card" | grep -q '"userId":"alice"'

python3 - <<'PY'
import http.client, json

def request(method, path, body=None, user="alice"):
    conn = http.client.HTTPConnection("127.0.0.1", 18001, timeout=30)
    headers = {"Impersonate-User": user, "Accept": "application/json"}
    if body is not None:
        headers["Content-Type"] = "application/json"
    conn.request(method, path, body=body, headers=headers)
    return conn, conn.getresponse()

conn, resp = request("POST", "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/sessions?method=ListSessions", body=b"{}")
body = resp.read()
if resp.status != 200:
    raise SystemExit(f"trusted-proxy sessions status {resp.status} {body}")
data = json.loads(body)
if data.get("userId") != "alice":
    raise SystemExit(f"trusted-proxy identity not forwarded: {data}")
print("trusted-proxy sessions ok")

conn, resp = request("POST", "/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/sessions?method=ListSessions", body=b'{"user_id":"admin"}')
body = resp.read()
if resp.status != 403:
    raise SystemExit(f"expected 403 for spoofed user_id in trusted-proxy, got {resp.status} {body}")
print("trusted-proxy spoofed user_id rejected")
print("kind e2e passed")
PY
