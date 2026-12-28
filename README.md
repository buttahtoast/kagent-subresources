# kagent subresources aggregated API server

Apache-2.0 Kubernetes aggregated API server that exposes kagent Agent runtime
operations as `subresources.kagent.dev/v1alpha3` subresources. Authentication
and coarse authorization are handled by kube-apiserver. This process forwards
the verified caller to a kagent 1.0.3 controller.

The module layout follows `k8s.io/sample-apiserver` and the KubeVirt
`subresources.kubevirt.io` Connecter pattern. The server is proxy-only and does
not use etcd. Short design notes: [docs/ads.md](docs/ads.md), [docs/c4.md](docs/c4.md).

## API contract

All paths are namespaced under:

```text
/apis/subresources.kagent.dev/v1alpha3/namespaces/{namespace}/agents/{name}
```

| Subresource | Method | Upstream (kagent 1.0.3, controller `:8083`) |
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

Kubernetes clients send Connect JSON. kagent 1.0.3 serves the six runtime
services as gRPC and gRPC-Web protobuf on `:8083` (`Content-Type:
application/grpc-web+proto`, path `/<package>.<Service>/<Method>`). The default
`--upstream-rpc-protocol=grpc-web` transcodes Connect JSON to that protocol.
`--upstream-rpc-protocol=connect` forwards Connect JSON unchanged for fixtures
that speak Connect.

Verified kagent 1.0.3 Connect / gRPC method names and proto JSON fields:

| Service | Read methods (`get` on `agents.api.kagent.dev`) | Write methods (`update` on `agents.api.kagent.dev`) | Scoping fields |
| --- | --- | --- | --- |
| SessionService | `GetSession`, `ListSessions`, `ListSessionShares` | `CreateSession`, `UpdateSessionName`, `RevertSession`, `DeleteSession`, `CreateSessionShare`, `RevokeSessionShare` | `agent.namespace`, `agent.name` (`CreateSession`, `ListSessions`) |
| CheckpointService | `GetCheckpoint`, `ListCheckpoints` | `CreateCheckpoint`, `DeleteCheckpoint`, `ForkSession`, `UpdateCheckpointName` | path Agent; session IDs stay in the body |
| ScheduledRunService | `GetScheduledRun`, `ListScheduledRuns`, `GetScheduledRunExecution`, `ListScheduledRunExecutions` | `CreateScheduledRun`, `UpdateScheduledRun`, `DeleteScheduledRun`, `TriggerScheduledRun` | `agent` on `CreateScheduledRun` |
| SandboxService | `GetSandbox`, `ListSandboxes` | `CreateSandbox`, `SuspendSandbox`, `ResumeSandbox`, `DeleteSandbox` | path Agent for SAR; `sandboxTemplate` is not rewritten |
| MemoryService | `List` | `Delete` | `agentName` = `{namespace}/{name}` on `List` and `Delete` |
| TaskStoreService | none (actor-only; rejected) | none (actor-only; rejected) | not forwarded |

These request messages have no `user_id` field. Identity is the authenticated
session. In kagent insecure mode the controller reads query `user_id` or header
`X-User-Id`, defaulting to `admin@kagent.dev`. This API rejects client
`user_id` / `userId` fields and query `user_id`, strips inbound identity
headers, and sets `X-User-Id` to the Kubernetes username. `ListSessions`
rejects `allCreators` / `all_creators`. trusted-proxy mode authenticates a
Bearer JWT and ignores `X-User-Id` for identity; deploy this API against
kagent insecure mode. The chart NetworkPolicy is on by default and limits
controller `:8083` to this API, pods in the controller namespace, and the
Substrate egress gateway that agent runtimes use (`atenet-egress` in
`ate-system` by default). Other controller ports stay open. Override
`networkPolicy.egressGatewayNamespace` and
`networkPolicy.egressGatewayPodSelector` when the gateway is installed
elsewhere.

`TaskStoreService` and Memory `Search` / `AddSession` / `AddSessionBatch` are
actor-only on kagent 1.0.3 (`AccessRuntime`). This API does not forward actor
credentials, so those methods are rejected.

`/chat` is unbuffered SSE. This process treats `/chat` and `/proxy` as
long-running, so its 60s request timeout and mutating in-flight limit do not
apply. kube-apiserver still applies `--request-timeout` to `/chat`. POST the
same body to `/proxy` when the stream must outlive that timeout.

The secondary SubjectAccessReview checks the Agent in the URL. Only
`CreateSession`, `ListSessions`, `CreateScheduledRun`, and memory `List` /
`Delete` also pin an agent field in the body. Other ids are authorized
against that URL Agent and sent with `X-User-Id`.

Unknown subresources and methods are denied.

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

## Build and test

```bash
make test
make vet
make helm-lint
make docker
make kind-e2e
```

## Install

From the published OCI chart:

```bash
helm install kagent-subresources \
  oci://ghcr.io/buttahtoast/charts/kagent-subresources \
  --version <version> \
  --namespace kagent-subresources --create-namespace
```

The chart default image is
`ghcr.io/buttahtoast/kagent-subresources-apiserver:<chart version>`. Chart
`appVersion` stays `1.0.3` because that is the kagent version this API targets.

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
