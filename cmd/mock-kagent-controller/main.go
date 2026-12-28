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

// mock-kagent-controller is a stand-in for kagent 1.0.3 on :8083.
// It serves agent cards, multi-chunk SSE chat, and Connect JSON for the six
// runtime services so the aggregated API can be verified without a full kagent install.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

func main() {
	addr := flag.String("listen", ":8083", "listen address")
	chunkDelay := flag.Duration("sse-chunk-delay", 150*time.Millisecond, "delay between SSE chat chunks")
	flag.Parse()

	s := newServer(*chunkDelay)
	log.Printf("mock kagent controller listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, s))
}

type server struct {
	chunkDelay time.Duration
	mu         sync.Mutex
	lastUser   string
	lastPath   string
	lastBody   []byte
}

func newServer(delay time.Duration) *server {
	return &server{chunkDelay: delay}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user := r.Header.Get("X-User-Id")
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.lastUser = user
	s.lastPath = r.URL.Path
	s.lastBody = body
	s.mu.Unlock()

	switch {
	case r.URL.Path == "/healthz":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	case r.URL.Path == "/debug/last":
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user": s.lastUser,
			"path": s.lastPath,
			"body": json.RawMessage(s.lastBody),
		})
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/.well-known/agent-card.json"):
		s.card(w, r, user)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/agents/"):
		s.chat(w, r, user)
	case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "Service/"):
		s.connect(w, r, user, body)
	default:
		http.NotFound(w, r)
	}
}

func (s *server) card(w http.ResponseWriter, r *http.Request, user string) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	ns, name := "", ""
	if len(parts) >= 3 && parts[0] == "agents" {
		ns, name = parts[1], parts[2]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":        name,
		"description": "mock agent",
		"url":         fmt.Sprintf("http://mock/agents/%s/%s", ns, name),
		"userId":      user,
		"version":     "1.0.3",
	})
}

func (s *server) chat(w http.ResponseWriter, r *http.Request, user string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(w, "data: {\"chunk\":%d,\"userId\":%q}\n\n", i, user)
		flusher.Flush()
		if i < 3 {
			time.Sleep(s.chunkDelay)
		}
	}
}

func (s *server) connect(w http.ResponseWriter, r *http.Request, user string, body []byte) {
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	if payload == nil {
		payload = map[string]any{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"path":    r.URL.Path,
		"userId":  user,
		"request": payload,
	})
}
