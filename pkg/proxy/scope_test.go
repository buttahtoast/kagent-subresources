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

import (
	"encoding/json"
	"testing"
)

func TestScopeConnectJSONInjectsAgent(t *testing.T) {
	out, err := ScopeConnectJSON(SubresourceSessions, "CreateSession", "team-a", "writer", "alice", []byte(`{"requestId":"r1"}`))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	agent := obj["agent"].(map[string]any)
	if agent["namespace"] != "team-a" || agent["name"] != "writer" {
		t.Fatalf("agent not injected: %#v", agent)
	}
}

func TestScopeConnectJSONRejectsCrossNamespace(t *testing.T) {
	_, err := ScopeConnectJSON(SubresourceSessions, "CreateSession", "team-a", "writer", "alice", []byte(`{"agent":{"namespace":"other","name":"writer"},"requestId":"r1"}`))
	if err == nil {
		t.Fatal("expected cross-namespace rejection")
	}
}

func TestScopeConnectJSONRejectsSpoofedUserID(t *testing.T) {
	_, err := ScopeConnectJSON(SubresourceSessions, "ListSessions", "team-a", "writer", "alice", []byte(`{"user_id":"admin"}`))
	if err == nil {
		t.Fatal("expected spoofed user_id rejection")
	}
	_, err = ScopeConnectJSON(SubresourceSessions, "ListSessions", "team-a", "writer", "alice", []byte(`{"userId":"admin"}`))
	if err == nil {
		t.Fatal("expected spoofed userId rejection")
	}
}

func TestScopeConnectJSONRejectsAllCreators(t *testing.T) {
	_, err := ScopeConnectJSON(SubresourceSessions, "ListSessions", "team-a", "writer", "alice", []byte(`{"allCreators":true}`))
	if err == nil {
		t.Fatal("expected allCreators rejection")
	}
	_, err = ScopeConnectJSON(SubresourceSessions, "ListSessions", "team-a", "writer", "alice", []byte(`{"all_creators":true}`))
	if err == nil {
		t.Fatal("expected all_creators rejection")
	}
	out, err := ScopeConnectJSON(SubresourceSessions, "ListSessions", "team-a", "writer", "alice", []byte(`{"allCreators":false}`))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if _, ok := obj["allCreators"]; ok {
		t.Fatalf("false allCreators should be dropped: %#v", obj)
	}
}

func TestScopeConnectJSONMemoryAgentName(t *testing.T) {
	out, err := ScopeConnectJSON(SubresourceMemories, "List", "team-a", "writer", "alice", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["agentName"] != "team-a/writer" {
		t.Fatalf("agentName = %v", obj["agentName"])
	}
	_, err = ScopeConnectJSON(SubresourceMemories, "List", "team-a", "writer", "alice", []byte(`{"agentName":"other/writer"}`))
	if err == nil {
		t.Fatal("expected agentName mismatch rejection")
	}
}

func TestLookupUnknownMethod(t *testing.T) {
	if _, ok := LookupMethod(SubresourceSessions, "Explode"); ok {
		t.Fatal("unknown method should be denied")
	}
	if _, ok := LookupMethod(SubresourceSessions, "GetSession"); !ok {
		t.Fatal("GetSession should be allowlisted")
	}
	m, _ := LookupMethod(SubresourceSessions, "GetSession")
	if m.AgentVerb() != VerbGet {
		t.Fatalf("GetSession verb = %s", m.AgentVerb())
	}
	m, _ = LookupMethod(SubresourceSessions, "CreateSession")
	if m.AgentVerb() != VerbUpdate {
		t.Fatalf("CreateSession verb = %s", m.AgentVerb())
	}
	task, ok := LookupMethod(SubresourceTasks, "GetTask")
	if !ok || !IsActorOnly(task) {
		t.Fatal("GetTask should be actor-only")
	}
	search, ok := LookupMethod(SubresourceMemories, "Search")
	if !ok || !IsActorOnly(search) {
		t.Fatal("Search should be actor-only")
	}
	list, _ := LookupMethod(SubresourceMemories, "List")
	if IsActorOnly(list) {
		t.Fatal("memory List is not actor-only")
	}
}
