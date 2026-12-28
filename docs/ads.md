# Architecture decisions

Proxy-only aggregated API for kagent Agent runtime calls. Five decisions.

1. **No etcd.** `subresources.kagent.dev/v1alpha3` does not store Agents. The parent `agents` type exists so discovery can advertise subresources. Canonical Agents stay in `api.kagent.dev`.

2. **Identity is the Kubernetes user.** The handler rejects client `user_id` / `userId` and query `user_id`, strips inbound identity headers, and sets `X-User-Id` to the authenticated username. Deploy this against kagent insecure mode. The controller's trusted-proxy mode ignores `X-User-Id`.

3. **Two authorization checks.** kube-apiserver authenticates the caller and enforces RBAC on the subresource (`get` for card, `create` for POST). With `--enforce-agent-sar` (default), this process also sends a SubjectAccessReview for `get` or `update` on the URL Agent. Only `CreateSession`, `ListSessions`, `CreateScheduledRun`, and memory `List` / `Delete` also pin an agent field in the body. The reader role gets `create` on POST subresources only while that gate is on. `ListSessions` rejects `allCreators`. Actor-only RPCs (TaskStore, memory `Search` / `AddSession` / `AddSessionBatch`) are rejected. Decisions are cached by user, uid, groups, extra, namespace, name, and verb.

4. **Upstream is gRPC-Web.** Default `--upstream-rpc-protocol=grpc-web` transcodes Connect JSON to kagent 1.0.3 on `:8083`. `connect` forwards Connect JSON unchanged, for fixtures. Chat SSE is long-running on this process. `/proxy` is the same stream under the subresource name kube-apiserver already exempts from `--request-timeout`.

5. **Port 8083 is limited by default.** The chart NetworkPolicy allows `:8083` from this API, from pods in the controller namespace, and from the Substrate egress gateway that agent runtimes use to reach the controller. Defaults match Substrate 1.0.0: namespace `ate-system`, pod label `app: atenet-egress`. Override `networkPolicy.egressGatewayNamespace` and `networkPolicy.egressGatewayPodSelector` when the gateway is installed elsewhere. `networkPolicy.extraIngress` cannot open `:8083`. Every other port stays open, so probes, metrics, UI, and actors on those ports are unchanged.
