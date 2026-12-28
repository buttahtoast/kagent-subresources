/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package proxy

// Subresource names advertised under agents/.
const (
	SubresourceCard = "card"
	SubresourceChat = "chat"
	// SubresourceProxy is the same chat stream as SubresourceChat. kube-apiserver
	// already treats the subresource name "proxy" as long-running, so this name
	// is how a stream outlives kube-apiserver's --request-timeout.
	SubresourceProxy         = "proxy"
	SubresourceSessions      = "sessions"
	SubresourceTasks         = "tasks"
	SubresourceMemories      = "memories"
	SubresourceScheduledRuns = "scheduledruns"
	SubresourceSandboxes     = "sandboxes"
	SubresourceCheckpoints   = "checkpoints"
)

// Agent verbs used for the optional secondary SAR on agents.api.kagent.dev.
const (
	VerbGet    = "get"
	VerbUpdate = "update"
)

// Method describes one allowlisted Connect RPC.
type Method struct {
	Name        string
	Service     string
	FullName    string
	RequestMsg  string
	ResponseMsg string
	ReadOnly    bool
}

func (m Method) AgentVerb() string {
	if m.ReadOnly {
		return VerbGet
	}
	return VerbUpdate
}

// ConnectServices maps URL subresource names to kagent service full names.
var ConnectServices = map[string]string{
	SubresourceSessions:      "kagent.api.v1.SessionService",
	SubresourceTasks:         "kagent.runtime.v1.TaskStoreService",
	SubresourceMemories:      "kagent.runtime.v1.MemoryService",
	SubresourceScheduledRuns: "kagent.api.v1.ScheduledRunService",
	SubresourceSandboxes:     "kagent.api.v1.SandboxService",
	SubresourceCheckpoints:   "kagent.api.v1.CheckpointService",
}

// Methods is the allowlist of Connect RPCs, keyed by subresource then method name.
// Read/write follows kagent 1.0.3 and 1.1.1 grpcserver policy: AccessRead is
// read-only; create/update/delete/runtime mutations require update on the Agent.
var Methods = map[string]map[string]Method{}

func init() {
	register := func(sub, service, reqPrefix, respPrefix string, readOnly []string, write []string) {
		Methods[sub] = map[string]Method{}
		add := func(name string, ro bool) {
			Methods[sub][name] = Method{
				Name:        name,
				Service:     service,
				FullName:    "/" + service + "/" + name,
				RequestMsg:  reqPrefix + name + "Request",
				ResponseMsg: respPrefix + name + "Response",
				ReadOnly:    ro,
			}
		}
		for _, n := range readOnly {
			add(n, true)
		}
		for _, n := range write {
			add(n, false)
		}
	}

	register(SubresourceSessions, "kagent.api.v1.SessionService", "kagent.api.v1.", "kagent.api.v1.",
		[]string{"GetSession", "ListSessions", "ListSessionShares"},
		[]string{"CreateSession", "UpdateSessionName", "RevertSession", "UpgradeSession", "DeleteSession", "CreateSessionShare", "RevokeSessionShare"},
	)
	register(SubresourceCheckpoints, "kagent.api.v1.CheckpointService", "kagent.api.v1.", "kagent.api.v1.",
		[]string{"GetCheckpoint", "ListCheckpoints"},
		[]string{"CreateCheckpoint", "DeleteCheckpoint", "ForkSession", "UpdateCheckpointName"},
	)
	register(SubresourceScheduledRuns, "kagent.api.v1.ScheduledRunService", "kagent.api.v1.", "kagent.api.v1.",
		[]string{"GetScheduledRun", "ListScheduledRuns", "GetScheduledRunExecution", "ListScheduledRunExecutions"},
		[]string{"CreateScheduledRun", "UpdateScheduledRun", "DeleteScheduledRun", "TriggerScheduledRun"},
	)
	register(SubresourceSandboxes, "kagent.api.v1.SandboxService", "kagent.api.v1.", "kagent.api.v1.",
		[]string{"GetSandbox", "ListSandboxes"},
		[]string{"CreateSandbox", "SuspendSandbox", "ResumeSandbox", "DeleteSandbox"},
	)

	// MemoryService request/response names are prefixed with the service name.
	Methods[SubresourceMemories] = map[string]Method{}
	addMemory := func(name string, ro bool) {
		Methods[SubresourceMemories][name] = Method{
			Name:        name,
			Service:     "kagent.runtime.v1.MemoryService",
			FullName:    "/kagent.runtime.v1.MemoryService/" + name,
			RequestMsg:  "kagent.runtime.v1.MemoryService" + name + "Request",
			ResponseMsg: "kagent.runtime.v1.MemoryService" + name + "Response",
			ReadOnly:    ro,
		}
	}
	addMemory("List", true)
	addMemory("Search", true)
	addMemory("AddSession", false)
	addMemory("AddSessionBatch", false)
	addMemory("Delete", false)

	Methods[SubresourceTasks] = map[string]Method{}
	addTask := func(name string, ro bool) {
		Methods[SubresourceTasks][name] = Method{
			Name:        name,
			Service:     "kagent.runtime.v1.TaskStoreService",
			FullName:    "/kagent.runtime.v1.TaskStoreService/" + name,
			RequestMsg:  "kagent.runtime.v1.TaskStoreService" + name + "Request",
			ResponseMsg: "kagent.runtime.v1.TaskStoreService" + name + "Response",
			ReadOnly:    ro,
		}
	}
	addTask("GetTask", true)
	addTask("ListTasks", true)
	addTask("CreateTask", false)
	addTask("UpdateTask", false)
	addTask("SettleTask", false)
	addTask("ReportIdle", false)
}

// LookupMethod returns the allowlisted method for a subresource.
func LookupMethod(subresource, method string) (Method, bool) {
	ms, ok := Methods[subresource]
	if !ok {
		return Method{}, false
	}
	m, ok := ms[method]
	return m, ok
}

// KnownSubresource reports whether name is a served Agent subresource.
func KnownSubresource(name string) bool {
	switch name {
	case SubresourceCard, SubresourceChat, SubresourceProxy:
		return true
	default:
		_, ok := ConnectServices[name]
		return ok
	}
}

// IsActorOnly reports RPCs that kagent 1.0.3 and 1.1.1 serve only to runtime
// actors. This API authenticates as the Kubernetes user and does not forward
// actor credentials, so those RPCs cannot be forwarded.
func IsActorOnly(m Method) bool {
	if m.Service == "kagent.runtime.v1.TaskStoreService" {
		return true
	}
	if m.Service != "kagent.runtime.v1.MemoryService" {
		return false
	}
	switch m.Name {
	case "Search", "AddSession", "AddSessionBatch":
		return true
	default:
		return false
	}
}
