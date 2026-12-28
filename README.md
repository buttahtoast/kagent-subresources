# kagent subresources aggregated API server

Apache-2.0 Kubernetes aggregated API server that exposes kagent Agent runtime
operations as `subresources.kagent.dev/v1alpha3` subresources. Authentication
and coarse authorization are handled by kube-apiserver. This process forwards
the verified caller to a kagent controller. The default upstream contract is
kagent 1.1.1. kagent 1.0.3 remains usable for the methods that release serves.

The module layout follows `k8s.io/sample-apiserver` and the KubeVirt
`subresources.kubevirt.io` Connecter pattern. The server is proxy-only and does
not use etcd. Short design notes: [docs/ads.md](docs/ads.md), [docs/c4.md](docs/c4.md).

## API contract

All paths are namespaced under:

```text
/apis/subresources.kagent.dev/v1alpha3/namespaces/{namespace}/agents/{name}
```

| Subresource | Method | Upstream (kagent controller `:8083`) |
| --- | --- | --- |
| `/card` | `GET` | `GET /agents/{namespace}/{name}/.well-known/agent-card.json` |
| `/chat` | `POST` | `POST /agents/{namespace}/{name}` (A2A JSON-RPC, unbuffered SSE) |
| `/proxy` | `POST` | Same stream as `/chat`. kube-apiserver treats this subresource as long-running |
| `/sessions?method=` | `POST` | `kagent.api.v1.SessionService` |
| `/tasks?method=` | `POST` | `kagent.runtime.v1.TaskStoreService` |
| `/memories?method=` | `POST` | `kagent.runtime.v1.MemoryService` |
| `/scheduledruns?method=` | `POST` | `kagent.api.v1.ScheduledRunService` |
| `/sandboxes?method=` | `POST` | `kagent.api.v1.SandboxService` |
| `/checkpoints?method=` | `POST` | `kagent.api.v1.CheckpointService` |

Kubernetes clients send Connect JSON. kagent 1.0.3 and 1.1.1 serve the six
runtime services as gRPC and gRPC-Web protobuf on `:8083` (`Content-Type:
application/grpc-web+proto`, path `/<package>.<Service>/<Method>`). The default
`--upstream-rpc-protocol=grpc-web` transcodes Connect JSON to that protocol.
`--upstream-rpc-protocol=connect` forwards Connect JSON unchanged for fixtures
that speak Connect.

Verified Connect / gRPC method names and proto JSON fields:

| Service | Read methods (`get` on `agents.api.kagent.dev`) | Write methods (`update` on `agents.api.kagent.dev`) | Scoping fields |
| --- | --- | --- | --- |
| SessionService | `GetSession`, `ListSessions`, `ListSessionShares` | `CreateSession`, `UpdateSessionName`, `RevertSession`, `UpgradeSession`, `DeleteSession`, `CreateSessionShare`, `RevokeSessionShare` | `agent.namespace`, `agent.name` (`CreateSession`, `ListSessions`) |
| CheckpointService | `GetCheckpoint`, `ListCheckpoints` | `CreateCheckpoint`, `DeleteCheckpoint`, `ForkSession`, `UpdateCheckpointName` | path Agent; session IDs stay in the body |
| ScheduledRunService | `GetScheduledRun`, `ListScheduledRuns`, `GetScheduledRunExecution`, `ListScheduledRunExecutions` | `CreateScheduledRun`, `UpdateScheduledRun`, `DeleteScheduledRun`, `TriggerScheduledRun` | `agent` on `CreateScheduledRun` |
| SandboxService | `GetSandbox`, `ListSandboxes` | `CreateSandbox`, `SuspendSandbox`, `ResumeSandbox`, `DeleteSandbox` | path Agent for SAR; `sandboxTemplate` is not rewritten |
| MemoryService | `List` | `Delete` | `agentName` = `{namespace}/{name}` on `List` and `Delete` |
| TaskStoreService | none (actor-only; rejected) | none (actor-only; rejected) | not forwarded |

`UpgradeSession` is a kagent 1.1.1 method. A 1.0.3 controller returns
unimplemented for that RPC. The public subresource paths and Connect JSON
request shape are otherwise unchanged.

These request messages have no `user_id` field. Identity is the authenticated
session. This API rejects client `user_id` / `userId` fields and query
`user_id`, and strips inbound identity headers, including a client-supplied
`Authorization` header.

`--upstream-auth-mode=insecure` (default) sets `X-User-Id` to the Kubernetes
username. That matches kagent insecure mode, which reads query `user_id` or
header `X-User-Id` and defaults to `admin@kagent.dev`.

`--upstream-auth-mode=trusted-proxy` mints a short-lived HS256 Bearer JWT on
every card, chat, `/proxy`, and runtime call. kagent `ProxyAuthenticator` in
1.0.3 and 1.1.1 requires exactly one `Authorization: Bearer` JWT, reads the
user from `server.auth.userIdClaim` (default `sub`, falling back to `sub` when
a custom claim is empty), and rejects a present `exp` that is not a future
Unix timestamp. It does not verify the JWT signature. Set
`--upstream-jwt-user-claim` to the same claim the controller uses. Groups are
omitted unless `--upstream-jwt-include-groups=true`.

`ListSessions` rejects `allCreators` / `all_creators`. The chart NetworkPolicy
is on by default and limits controller `:8083` to this API, pods in the
controller namespace, and the Substrate egress gateway that agent runtimes use
(`atenet-egress` in `ate-system` by default). Substrate 1.1.0 still uses that
gateway name and `app: atenet-egress` label. Other controller ports stay open.
Override `networkPolicy.egressGatewayNamespace` and
`networkPolicy.egressGatewayPodSelector` when the gateway is installed
elsewhere.

Trusted-proxy mode depends on that isolation. Any pod that can open `:8083`
can present a JWT for any user, because the controller parses claims without
checking the signature.

When kagent token propagation is enabled, the controller stores the inbound
Bearer token and the agent runtime later reads it from the A2A request. With
STS exchange configured, that minted JWT is the subject token. The STS must
accept tokens from this API's issuer, or exchange will fail. Without STS, the
minted JWT is forwarded to tools as the caller credential.

`TaskStoreService` (including 1.1.1 `ReportIdle`) and Memory `Search` /
`AddSession` / `AddSessionBatch` are actor-only on kagent 1.0.3 and 1.1.1
(`AccessRuntime`). This API does not forward actor credentials, so those
methods are rejected.

`/chat` is unbuffered SSE. This process treats `/chat` and `/proxy` as
long-running, so its 60s request timeout and mutating in-flight limit do not
apply. kube-apiserver still applies `--request-timeout` to `/chat`. POST the
same body to `/proxy` when the stream must outlive that timeout. Raise
`--upstream-jwt-ttl` above the longest chat if the controller may forward the
minted credential after the default 15 minutes.

The secondary SubjectAccessReview checks the Agent in the URL. Only
`CreateSession`, `ListSessions`, `CreateScheduledRun`, and memory `List` /
`Delete` also pin an agent field in the body. Other ids are authorized
against that URL Agent and sent with the configured upstream identity.

Unknown subresources and methods are denied.

Controller `/healthz` on this API still probes the controller HTTP listener.
kagent 1.1.1 answers unmatched paths on `:8083` with HTTP 200, and the chart
readiness probe uses `/health` on the same port. Default controller pod labels
remain `app.kubernetes.io/name: kagent` and
`app.kubernetes.io/component: controller`.

## Authorization

1. kube-apiserver authenticates the caller and checks RBAC on the subresource.
   `GET` maps to verb `get`; `POST` maps to verb `create`.
2. When `--enforce-agent-sar=true` (default), this server performs a
   SubjectAccessReview on `agents.api.kagent.dev`: `get` for card and
   read-only Connect methods, `update` for chat and mutating Connect methods.
   That check does not by itself prove the body id belongs to the URL Agent,
   except for the RPCs that carry an agent key. Decisions are cached in memory
   by user, uid, groups, extra, namespace, name, and verb.
   `kagent-subresources-reader` is granted `create` on POST subresources only
   while this gate is on. POST reads and writes are the same RBAC verb.

Example ClusterRoles `kagent-subresources-reader` and
`kagent-subresources-writer` are installed by the Helm chart.

## Upstream authentication flags

| Flag | Default | Purpose |
| --- | --- | --- |
| `--upstream-auth-mode` | `insecure` | `insecure` or `trusted-proxy` |
| `--upstream-jwt-user-claim` | `sub` | Claim that carries the Kubernetes username |
| `--upstream-jwt-include-groups` | `false` | Copy Kubernetes groups into the JWT |
| `--upstream-jwt-groups-claim` | `groups` | Claim used when groups are included |
| `--upstream-jwt-issuer` | `kagent-subresources` | `iss` claim |
| `--upstream-jwt-audience` | empty | Optional `aud` claim |
| `--upstream-jwt-ttl` | `15m` | Token lifetime |
| `--upstream-jwt-signing-key-file` | empty | HMAC key file; required in trusted-proxy mode |

Helm values: `kagent.authMode`, `kagent.jwt.userClaim`,
`kagent.jwt.includeGroups`, `kagent.jwt.groupsClaim`, `kagent.jwt.issuer`,
`kagent.jwt.audience`, `kagent.jwt.ttl`, and `kagent.jwt.signingKeySecret`.
When `kagent.authMode=trusted-proxy` and no Secret name is set, the chart
creates `<fullname>-jwt`.

## Build and test

```bash
make test
make vet
make helm-lint
make helm-label-check
make docker
make kind-e2e
```

`hack/verify-kagent-authn.sh` mints a JWT and checks it with the real kagent
1.1.1 `ProxyAuthenticator`.

## Install

From the published OCI chart:

```bash
helm install kagent-subresources \
  oci://ghcr.io/buttahtoast/charts/kagent-subresources \
  --version <version> \
  --namespace kagent-subresources --create-namespace
```

The chart default image is
`ghcr.io/buttahtoast/kagent-subresources-apiserver:<chart version>`, with
semver build metadata (`+...`) stripped from the tag. Chart `appVersion` is
`1.1.1` because that is the kagent version this API targets.

From a local checkout:

```bash
helm install kagent-subresources charts/kagent-subresources \
  --namespace kagent-subresources --create-namespace
```

TLS defaults to a chart-generated CA. Set `tls.certManager.enabled=true` to
issue a cert-manager `Certificate` and inject the APIService CA with
`cert-manager.io/inject-ca-from`.

## Release

Push a semver tag. The release workflow runs tests, vet, Helm lint, and the
kind e2e, then publishes the multi-arch image, the OCI chart, and a GitHub
release with generated notes.

```bash
git tag v0.1.0
git push origin v0.1.0
```

That tag publishes:

- `ghcr.io/buttahtoast/kagent-subresources-apiserver:0.1.0`
- `oci://ghcr.io/buttahtoast/charts/kagent-subresources` at chart version `0.1.0`

## License

Apache License 2.0. See [LICENSE](LICENSE). Source files carry the same Apache
header used by kagent.
