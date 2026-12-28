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
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"k8s.io/apiserver/pkg/authentication/user"
)

func TestApplyUpstreamIdentityOverwritesClientHeaders(t *testing.T) {
	h := make(http.Header)
	h.Set("Authorization", "Bearer client")
	h.Set("X-User-Id", "spoofed")
	h.Set("Impersonate-User", "admin")
	if err := ApplyUpstreamIdentity(h, &user.DefaultInfo{Name: "alice"}, DefaultUpstreamAuth()); err != nil {
		t.Fatal(err)
	}
	if h.Get("X-User-Id") != "alice" {
		t.Fatalf("X-User-Id = %s", h.Get("X-User-Id"))
	}
	if h.Get("Authorization") != "" || h.Get("Impersonate-User") != "" {
		t.Fatalf("client identity headers were forwarded: %v", h)
	}
}

func TestTrustedProxyMintsBearerAndDropsClientIdentity(t *testing.T) {
	auth := trustedProxyAuth(t)
	auth.UserClaim = "email"
	auth.IncludeGroups = true
	h := make(http.Header)
	h.Set("Authorization", "Bearer client-token")
	h.Set("X-User-Id", "spoofed")
	h.Set("X-Forwarded-Email", "attacker@example.com")
	info := &user.DefaultInfo{Name: "alice@example.com", Groups: []string{"devs", "system:authenticated"}}
	if err := ApplyUpstreamIdentity(h, info, auth); err != nil {
		t.Fatal(err)
	}
	if h.Get("X-User-Id") != "" {
		t.Fatalf("trusted-proxy forwarded X-User-Id %q", h.Get("X-User-Id"))
	}
	got := h.Get("Authorization")
	if !strings.HasPrefix(got, "Bearer ") {
		t.Fatalf("Authorization = %q", got)
	}
	if strings.Contains(got, "client-token") {
		t.Fatal("client Authorization was forwarded")
	}
	claims := parseUnverifiedClaims(t, strings.TrimPrefix(got, "Bearer "))
	if claims["email"] != "alice@example.com" || claims["sub"] != "alice@example.com" {
		t.Fatalf("claims %#v", claims)
	}
	groups, _ := claims["groups"].([]any)
	if len(groups) != 2 {
		t.Fatalf("groups %#v", claims["groups"])
	}
}

func TestMintedJWTHasExpiryAndHS256Header(t *testing.T) {
	auth := trustedProxyAuth(t)
	now := time.Unix(1_800_000_000, 0)
	auth.Now = func() time.Time { return now }
	auth.TTL = 5 * time.Minute
	token, err := MintUpstreamJWT(&user.DefaultInfo{Name: "alice"}, auth)
	if err != nil {
		t.Fatal(err)
	}
	headerJSON, _, _ := strings.Cut(token, ".")
	raw, err := base64.RawURLEncoding.DecodeString(headerJSON)
	if err != nil {
		t.Fatal(err)
	}
	var header map[string]any
	if err := json.Unmarshal(raw, &header); err != nil {
		t.Fatal(err)
	}
	if header["alg"] != "HS256" {
		t.Fatalf("alg = %v", header["alg"])
	}
	claims := parseUnverifiedClaims(t, token)
	if int64(claims["exp"].(float64)) != now.Add(5*time.Minute).Unix() {
		t.Fatalf("exp = %v", claims["exp"])
	}
}

func trustedProxyAuth(t *testing.T) UpstreamAuth {
	t.Helper()
	return UpstreamAuth{
		Mode:        AuthModeTrustedProxy,
		UserClaim:   "sub",
		GroupsClaim: "groups",
		Issuer:      "kagent-subresources",
		TTL:         15 * time.Minute,
		SigningKey:  []byte("0123456789abcdef0123456789abcdef"),
	}
}

func parseUnverifiedClaims(t *testing.T, token string) jwt.MapClaims {
	t.Helper()
	claims := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(token, claims); err != nil {
		t.Fatal(err)
	}
	return claims
}
