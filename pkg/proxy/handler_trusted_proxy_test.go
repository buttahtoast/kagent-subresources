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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestTrustedProxyCardMintsJWT(t *testing.T) {
	auth := trustedProxyAuth(t)
	auth.UserClaim = "email"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-User-Id") != "" {
			t.Errorf("X-User-Id leaked: %s", r.Header.Get("X-User-Id"))
		}
		got := r.Header.Get("Authorization")
		if !strings.HasPrefix(got, "Bearer ") || strings.Contains(got, "stolen") {
			t.Errorf("Authorization = %q", got)
		}
		claims := jwt.MapClaims{}
		if _, _, err := jwt.NewParser().ParseUnverified(strings.TrimPrefix(got, "Bearer "), claims); err != nil {
			t.Errorf("jwt: %v", err)
		}
		if claims["email"] != "alice" {
			t.Errorf("email claim = %v", claims["email"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"writer"}`))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, Auth: auth, EnforceAgentSAR: false})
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

func TestTrustedProxyConnectMintsJWT(t *testing.T) {
	auth := trustedProxyAuth(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-User-Id") != "" {
			t.Errorf("X-User-Id leaked")
		}
		got := r.Header.Get("Authorization")
		claims := jwt.MapClaims{}
		if _, _, err := jwt.NewParser().ParseUnverified(strings.TrimPrefix(got, "Bearer "), claims); err != nil {
			t.Errorf("jwt: %v", err)
		}
		if claims["sub"] != "alice" {
			t.Errorf("sub = %v", claims["sub"])
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sessions":[]}`))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	h, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, Auth: auth, EnforceAgentSAR: false})
	if err != nil {
		t.Fatal(err)
	}
	req := withUser(httptest.NewRequest(http.MethodPost, "/sessions?method=ListSessions", strings.NewReader(`{}`)), "alice")
	req.Header.Set("Authorization", "Bearer stolen")
	rec := httptest.NewRecorder()
	h.ServeAgent(rec, req, "team-a", "writer", SubresourceSessions)
	if rec.Code != 200 {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestUpgradeSessionIsAllowlisted(t *testing.T) {
	if _, ok := LookupMethod(SubresourceSessions, "UpgradeSession"); !ok {
		t.Fatal("UpgradeSession should be allowlisted for kagent 1.1.1")
	}
	method, ok := LookupMethod(SubresourceTasks, "ReportIdle")
	if !ok {
		t.Fatal("ReportIdle should be registered")
	}
	if !IsActorOnly(method) {
		t.Fatal("ReportIdle is actor-only")
	}
}

func TestTrustedProxyRequiresSigningKey(t *testing.T) {
	u, _ := url.Parse("http://127.0.0.1:1")
	_, err := NewHandler(Config{UpstreamURL: u, Protocol: ProtocolConnect, Auth: UpstreamAuth{Mode: AuthModeTrustedProxy}})
	if err == nil {
		t.Fatal("expected signing key error")
	}
}
