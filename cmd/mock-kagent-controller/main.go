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

// mock-kagent-controller is a stand-in for kagent on :8083.
// It serves agent cards, multi-chunk SSE chat, and Connect JSON for the six
// runtime services so the aggregated API can be verified without a full kagent install.
package main

import (
	"encoding/base64"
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
	authMode := flag.String("auth-mode", "insecure", "insecure or trusted-proxy")
	userClaim := flag.String("user-claim", "sub", "JWT claim used as the user id in trusted-proxy mode")
	flag.Parse()

	s := newServer(*chunkDelay, *authMode, *userClaim)
	log.Printf("mock kagent controller listening on %s auth-mode=%s", *addr, *authMode)
	log.Fatal(http.ListenAndServe(*addr, s))
}

type server struct {
	chunkDelay time.Duration
	authMode   string
	userClaim  string
	mu         sync.Mutex
	lastUser   string
	lastPath   string
	lastBody   []byte
	lastAuth   string
}

func newServer(delay time.Duration, authMode, userClaim string) *server {
	if userClaim == "" {
		userClaim = "sub"
	}
	return &server{chunkDelay: delay, authMode: authMode, userClaim: userClaim}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, err := s.identify(r)
	if err != nil && r.URL.Path != "/healthz" && r.URL.Path != "/debug/last" {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.lastUser = user
	s.lastPath = r.URL.Path
	s.lastBody = body
	s.lastAuth = r.Header.Get("Authorization")
	s.mu.Unlock()

	switch {
	case r.URL.Path == "/healthz":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	case r.URL.Path == "/debug/last":
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user":          s.lastUser,
			"path":          s.lastPath,
			"body":          json.RawMessage(s.lastBody),
			"authorization": s.lastAuth != "",
			"authMode":      s.authMode,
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

func (s *server) identify(r *http.Request) (string, error) {
	if s.authMode == "trusted-proxy" {
		return userFromBearer(r.Header.Get("Authorization"), s.userClaim)
	}
	user := r.Header.Get("X-User-Id")
	if user == "" {
		return "", fmt.Errorf("missing X-User-Id")
	}
	return user, nil
}

func userFromBearer(header, claim string) (string, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || token == "" {
		return "", fmt.Errorf("missing bearer token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("malformed jwt")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", err
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return "", err
	}
	if raw, exists := claims["exp"]; exists {
		seconds, ok := raw.(float64)
		if !ok || seconds <= float64(time.Now().Unix()) {
			return "", fmt.Errorf("expired jwt")
		}
	}
	userID, _ := claims[claim].(string)
	if userID == "" && claim != "sub" {
		userID, _ = claims["sub"].(string)
	}
	if userID == "" {
		return "", fmt.Errorf("missing user claim")
	}
	return userID, nil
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
		"version":     "1.1.1",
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
