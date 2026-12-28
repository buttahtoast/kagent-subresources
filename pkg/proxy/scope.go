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
	"fmt"
	"strings"
)

// ScopeError is a client request that disagrees with the Agent path or caller.
type ScopeError struct {
	Message string
}

func (e *ScopeError) Error() string { return e.Message }

func scopeErrorf(format string, args ...any) error {
	return &ScopeError{Message: fmt.Sprintf(format, args...)}
}

var identityKeys = map[string]struct{}{
	"user_id": {},
	"userId":  {},
	"userID":  {},
	"userid":  {},
}

// ScopeConnectJSON binds a Connect JSON body to the path Agent and caller.
// Client-supplied identity fields are rejected. Agent references are injected
// when omitted and rejected when they name a different Agent.
func ScopeConnectJSON(subresource, method, namespace, name, user string, body []byte) ([]byte, error) {
	if len(strings.TrimSpace(string(body))) == 0 {
		body = []byte("{}")
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, scopeErrorf("request body is not valid JSON")
	}
	obj, ok := payload.(map[string]any)
	if !ok {
		return nil, scopeErrorf("request body must be a JSON object")
	}
	if err := rejectIdentity(obj, user); err != nil {
		return nil, err
	}
	if err := scopeAgentFields(subresource, method, namespace, name, obj); err != nil {
		return nil, err
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func rejectIdentity(v any, user string) error {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if _, bad := identityKeys[k]; bad {
				return scopeErrorf("request must not set %s; identity is taken from the authenticated user", k)
			}
			if k == "creator" {
				s, _ := child.(string)
				if s != "" && s != user {
					return scopeErrorf("creator %q does not match authenticated user", s)
				}
			}
			if err := rejectIdentity(child, user); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range t {
			if err := rejectIdentity(child, user); err != nil {
				return err
			}
		}
	}
	return nil
}

func scopeAgentFields(subresource, method, namespace, name string, obj map[string]any) error {
	agentKey := namespace + "/" + name

	if ns, ok := stringField(obj, "namespace"); ok && ns != "" && ns != namespace {
		return scopeErrorf("namespace %q does not match path namespace %q", ns, namespace)
	}

	if err := scopeResourceRef(obj, "agent", namespace, name); err != nil {
		return err
	}

	switch subresource {
	case SubresourceSessions:
		if method == "ListSessions" {
			if err := rejectAllCreators(obj); err != nil {
				return err
			}
		}
		if method == "CreateSession" || method == "ListSessions" {
			if err := ensureResourceRef(obj, "agent", namespace, name); err != nil {
				return err
			}
		}
	case SubresourceScheduledRuns:
		if method == "CreateScheduledRun" {
			if err := ensureResourceRef(obj, "agent", namespace, name); err != nil {
				return err
			}
		}
	case SubresourceMemories:
		if method == "List" || method == "Delete" {
			if err := ensureAgentName(obj, agentKey); err != nil {
				return err
			}
		}
	}

	if raw, ok := obj["agentName"]; ok {
		if err := checkAgentName(raw, agentKey); err != nil {
			return err
		}
	}
	if raw, ok := obj["agent_name"]; ok {
		if err := checkAgentName(raw, agentKey); err != nil {
			return err
		}
		// Canonical proto JSON is camelCase.
		delete(obj, "agent_name")
		obj["agentName"] = raw
	}
	return nil
}

// rejectAllCreators blocks ListSessions from reading other creators' rows.
// A false value is dropped so the upstream default stays in force.
func rejectAllCreators(obj map[string]any) error {
	for _, key := range []string{"allCreators", "all_creators"} {
		raw, ok := obj[key]
		if !ok {
			continue
		}
		if raw == false {
			delete(obj, key)
			continue
		}
		return scopeErrorf("request must not set %s", key)
	}
	return nil
}

func ensureResourceRef(obj map[string]any, field, namespace, name string) error {
	raw, ok := obj[field]
	if !ok || raw == nil {
		obj[field] = map[string]any{"namespace": namespace, "name": name}
		return nil
	}
	return scopeResourceRef(obj, field, namespace, name)
}

func scopeResourceRef(obj map[string]any, field, namespace, name string) error {
	raw, ok := obj[field]
	if !ok || raw == nil {
		return nil
	}
	ref, ok := raw.(map[string]any)
	if !ok {
		return scopeErrorf("%s must be an object with namespace and name", field)
	}
	ns, _ := ref["namespace"].(string)
	n, _ := ref["name"].(string)
	if ns == "" {
		ref["namespace"] = namespace
		ns = namespace
	}
	if n == "" {
		ref["name"] = name
		n = name
	}
	if ns != namespace || n != name {
		return scopeErrorf("%s %s/%s does not match path agent %s/%s", field, ns, n, namespace, name)
	}
	return nil
}

func ensureAgentName(obj map[string]any, agentKey string) error {
	raw, ok := obj["agentName"]
	if !ok {
		raw, ok = obj["agent_name"]
	}
	if !ok || raw == nil || raw == "" {
		obj["agentName"] = agentKey
		delete(obj, "agent_name")
		return nil
	}
	return checkAgentName(raw, agentKey)
}

func checkAgentName(raw any, agentKey string) error {
	s, ok := raw.(string)
	if !ok {
		return scopeErrorf("agentName must be a string")
	}
	if s != "" && s != agentKey {
		return scopeErrorf("agentName %q does not match path agent %q", s, agentKey)
	}
	return nil
}

func stringField(obj map[string]any, key string) (string, bool) {
	v, ok := obj[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// ScopeChatJSON rejects A2A payloads that try to retarget another Agent or user.
func ScopeChatJSON(namespace, name, user string, body []byte) error {
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return scopeErrorf("request body is not valid JSON")
	}
	if err := rejectIdentity(payload, user); err != nil {
		return err
	}
	return walkChatScope(payload, namespace, name)
}

func walkChatScope(v any, namespace, name string) error {
	switch t := v.(type) {
	case map[string]any:
		if tenant, ok := t["tenant"].(string); ok && tenant != "" {
			want := namespace + "/" + name
			if tenant != want && tenant != name {
				return scopeErrorf("tenant %q does not match path agent %s/%s", tenant, namespace, name)
			}
		}
		if err := scopeResourceRef(t, "agent", namespace, name); err != nil {
			return err
		}
		if ns, ok := stringField(t, "namespace"); ok && ns != "" && ns != namespace {
			return scopeErrorf("namespace %q does not match path namespace %q", ns, namespace)
		}
		for _, child := range t {
			if err := walkChatScope(child, namespace, name); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range t {
			if err := walkChatScope(child, namespace, name); err != nil {
				return err
			}
		}
	}
	return nil
}
