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
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"k8s.io/apiserver/pkg/authentication/user"
)

const (
	// AuthModeInsecure forwards the Kubernetes username as X-User-Id.
	AuthModeInsecure = "insecure"
	// AuthModeTrustedProxy mints a Bearer JWT for kagent trusted-proxy mode.
	AuthModeTrustedProxy = "trusted-proxy"

	defaultJWTUserClaim   = "sub"
	defaultJWTGroupsClaim = "groups"
	defaultJWTIssuer      = "kagent-subresources"
	defaultJWTTTL         = 15 * time.Minute
)

// UpstreamAuth controls how this API identifies the caller to kagent.
type UpstreamAuth struct {
	Mode          string
	UserClaim     string
	IncludeGroups bool
	GroupsClaim   string
	Issuer        string
	Audience      string
	TTL           time.Duration
	SigningKey    []byte
	Now           func() time.Time
}

// DefaultUpstreamAuth returns insecure-mode settings.
func DefaultUpstreamAuth() UpstreamAuth {
	return UpstreamAuth{
		Mode:        AuthModeInsecure,
		UserClaim:   defaultJWTUserClaim,
		GroupsClaim: defaultJWTGroupsClaim,
		Issuer:      defaultJWTIssuer,
		TTL:         defaultJWTTTL,
	}
}

// Normalize fills defaults and checks trusted-proxy requirements.
func (a UpstreamAuth) Normalize() (UpstreamAuth, error) {
	if a.Mode == "" {
		a.Mode = AuthModeInsecure
	}
	if a.Mode != AuthModeInsecure && a.Mode != AuthModeTrustedProxy {
		return a, fmt.Errorf("upstream auth mode must be %s or %s", AuthModeInsecure, AuthModeTrustedProxy)
	}
	if a.UserClaim == "" {
		a.UserClaim = defaultJWTUserClaim
	}
	if a.GroupsClaim == "" {
		a.GroupsClaim = defaultJWTGroupsClaim
	}
	if a.Issuer == "" {
		a.Issuer = defaultJWTIssuer
	}
	if a.TTL <= 0 {
		a.TTL = defaultJWTTTL
	}
	if a.Now == nil {
		a.Now = time.Now
	}
	if a.Mode == AuthModeTrustedProxy && len(a.SigningKey) == 0 {
		return a, fmt.Errorf("trusted-proxy mode requires a JWT signing key")
	}
	return a, nil
}

// LoadSigningKey reads an HMAC key from path. Surrounding whitespace is trimmed.
func LoadSigningKey(path string) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("signing key file is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key := []byte(strings.TrimSpace(string(raw)))
	if len(key) == 0 {
		return nil, fmt.Errorf("signing key file %s is empty", path)
	}
	return key, nil
}

// ApplyUpstreamIdentity strips client-controlled identity headers and writes
// the credential kagent expects for the configured auth mode.
func ApplyUpstreamIdentity(h http.Header, info user.Info, auth UpstreamAuth) error {
	stripIdentityHeaders(h)
	if info == nil || info.GetName() == "" {
		return fmt.Errorf("authenticated user is required")
	}
	auth, err := auth.Normalize()
	if err != nil {
		return err
	}
	switch auth.Mode {
	case AuthModeTrustedProxy:
		token, err := MintUpstreamJWT(info, auth)
		if err != nil {
			return err
		}
		h.Set("Authorization", "Bearer "+token)
		return nil
	default:
		h.Set("X-User-Id", info.GetName())
		return nil
	}
}

func stripIdentityHeaders(h http.Header) {
	for _, key := range []string{
		"Authorization",
		"X-User-Id",
		"X-Remote-User",
		"X-Forwarded-User",
		"X-Forwarded-Email",
		"Impersonate-User",
		"Impersonate-Uid",
		"Impersonate-Group",
	} {
		h.Del(key)
	}
	for k := range h {
		if strings.HasPrefix(http.CanonicalHeaderKey(k), "Impersonate-Extra-") {
			h.Del(k)
		}
	}
}

// StripInboundIdentity removes query identity that kagent insecure mode would honor.
func StripInboundIdentity(r *http.Request) {
	q := r.URL.Query()
	if q.Has("user_id") {
		q.Del("user_id")
		r.URL.RawQuery = q.Encode()
	}
}
