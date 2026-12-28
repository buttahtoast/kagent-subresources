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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/endpoints/request"
)

type staticAuth struct{ allow bool }

func (s staticAuth) Allowed(ctx context.Context, subj Subject, namespace, name, verb string) (bool, error) {
	return s.allow, nil
}

func withUser(r *http.Request, name string) *http.Request {
	ctx := request.WithUser(r.Context(), &user.DefaultInfo{Name: name, Groups: []string{"devs"}})
	ctx = request.WithNamespace(ctx, "team-a")
	return r.WithContext(ctx)
}

func TestCardProxyForwardsIdentity(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/agents/team-a/writer/.well-known/agent-card.json" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("X-User-Id") != "alice" {
			t.Errorf("X-User-Id = %s", r.Header.Get("X-User-Id"))
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization leaked")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"writer"}`))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, Authorizer: staticAuth{true}, EnforceAgentSAR: true})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodGet, "/card", nil), "alice")
	req.Header.Set("Authorization", "Bearer stolen")
	req.Header.Set("X-User-Id", "admin")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceCard)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestNamespaceFromRequestPath(t *testing.T) {
	got := namespaceFromRequestPath("/apis/subresources.kagent.dev/v1alpha3/namespaces/team-a/agents/writer/card")
	if got != "team-a" {
		t.Fatalf("namespace = %q", got)
	}
}

func TestUnknownMethodDenied(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:1")
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodPost, "/sessions?method=Explode", strings.NewReader(`{}`)), "alice")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceSessions)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestSARDeny(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:1")
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: true, Authorizer: staticAuth{false}})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodGet, "/card", nil), "alice")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceCard)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestConnectSpoofRejected(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:1")
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodPost, "/sessions?method=ListSessions", strings.NewReader(`{"user_id":"admin"}`)), "alice")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceSessions)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestConnectForwardJSON(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/kagent.api.v1.SessionService/ListSessions" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("X-User-Id") != "alice" {
			t.Errorf("user %s", r.Header.Get("X-User-Id"))
		}
		body, _ := io.ReadAll(r.Body)
		var obj map[string]any
		_ = json.Unmarshal(body, &obj)
		agent := obj["agent"].(map[string]any)
		if agent["namespace"] != "team-a" || agent["name"] != "writer" {
			t.Errorf("agent %#v", agent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sessions":[]}`))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodPost, "/sessions?method=ListSessions", strings.NewReader(`{}`)), "alice")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceSessions)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestChatSSEUnbuffered(t *testing.T) {
	started := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-User-Id") != "alice" {
			t.Errorf("user %s", r.Header.Get("X-User-Id"))
		}
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: one\n\n"))
		flusher.Flush()
		close(started)
		time.Sleep(250 * time.Millisecond)
		_, _ = w.Write([]byte("data: two\n\n"))
		flusher.Flush()
	}))
	defer upstream.Close()

	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeAgent(w, withUser(r, "alice"), "team-a", "writer", SubresourceChat)
	}))
	defer front.Close()

	req, _ := http.NewRequest(http.MethodPost, front.URL, bytes.NewReader([]byte(`{"jsonrpc":"2.0","method":"SendStreamingMessage","id":1}`)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	gotFirst := make(chan string, 1)
	go func() {
		line, _ := reader.ReadString('\n')
		gotFirst <- line
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream did not start")
	}
	select {
	case line := <-gotFirst:
		if !strings.Contains(line, "one") {
			t.Fatalf("first chunk %q", line)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("first SSE chunk was buffered")
	}
}

func TestListSessionsAllCreatorsDoesNotReachUpstream(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("upstream called for allCreators: %s", r.URL.Path)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodPost, "/sessions?method=ListSessions", strings.NewReader(`{"allCreators":true}`)), "alice")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceSessions)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestActorOnlyMethodRejected(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("upstream called for actor method: %s", r.URL.Path)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct{ sub, method string }{
		{SubresourceTasks, "GetTask"},
		{SubresourceMemories, "Search"},
		{SubresourceMemories, "AddSession"},
	} {
		req := withUser(httptest.NewRequest(http.MethodPost, "/x?method="+target.method, strings.NewReader(`{}`)), "alice")
		rec := httptest.NewRecorder()
		h.ServeAgent(rec, req, "team-a", "writer", target.sub)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s/%s status %d body %s", target.sub, target.method, rec.Code, rec.Body.String())
		}
	}
}

func TestReadyRequiresHealthz2xx(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			t.Errorf("probed %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer up.Close()
	u, _ := url.Parse(up.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Ready(); err == nil {
		t.Fatal("expected unhealthy healthz")
	}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()
	u, _ = url.Parse(okSrv.URL)
	h, err = NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Ready(); err == nil {
		t.Fatal("redirect from healthz should not count as ready")
	}

	okSrv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer okSrv2.Close()
	u, _ = url.Parse(okSrv2.URL)
	h, err = NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Ready(); err != nil {
		t.Fatal(err)
	}
}

func TestChatIsLongRunning(t *testing.T) {
	if ChatIsLongRunning(nil) {
		t.Fatal("nil request info")
	}
	if !ChatIsLongRunning(&request.RequestInfo{IsResourceRequest: true, Subresource: SubresourceChat}) {
		t.Fatal("chat")
	}
	if !ChatIsLongRunning(&request.RequestInfo{IsResourceRequest: true, Subresource: SubresourceProxy}) {
		t.Fatal("proxy alias")
	}
	if ChatIsLongRunning(&request.RequestInfo{IsResourceRequest: true, Subresource: SubresourceSessions}) {
		t.Fatal("sessions is not long-running")
	}
}

func TestGRPCWebRoundTripListSessions(t *testing.T) {
	codec, err := NewCodec()
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/grpc-web+proto" {
			t.Errorf("content-type %s", r.Header.Get("Content-Type"))
		}
		raw, _ := io.ReadAll(r.Body)
		if len(raw) < 5 {
			t.Errorf("short frame")
		}
		resp, err := codec.JSONToProto("kagent.api.v1.ListSessionsResponse", []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/grpc-web+proto")
		_, _ = w.Write(EncodeGRPCWebFrame(resp))
		trailer := []byte("grpc-status:0\r\n")
		frame := make([]byte, 5+len(trailer))
		frame[0] = 0x80
		frame[4] = byte(len(trailer))
		copy(frame[5:], trailer)
		_, _ = w.Write(frame)
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolGRPCWeb, Codec: codec, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodPost, "/sessions?method=ListSessions", strings.NewReader(`{}`)), "alice")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceSessions)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}
