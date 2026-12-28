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

	"github.com/golang-jwt/jwt/v5"
	"k8s.io/apiserver/pkg/authentication/user"
)

// MintUpstreamJWT builds a short-lived HS256 JWT for kagent ProxyAuthenticator.
// The token always carries sub, the configured user claim, iss, iat, nbf, and
// exp. Groups are included only when requested. kagent 1.0.3 and 1.1.1 parse
// these claims without verifying the signature; the HMAC still produces a
// well-formed JWT header that those authenticators accept.
func MintUpstreamJWT(info user.Info, auth UpstreamAuth) (string, error) {
	auth, err := auth.Normalize()
	if err != nil {
		return "", err
	}
	if info == nil || info.GetName() == "" {
		return "", fmt.Errorf("authenticated user is required")
	}
	now := auth.Now()
	claims := jwt.MapClaims{
		"sub": info.GetName(),
		"iss": auth.Issuer,
		"iat": now.Unix(),
		"nbf": now.Unix(),
		"exp": now.Add(auth.TTL).Unix(),
	}
	if auth.UserClaim != "sub" {
		claims[auth.UserClaim] = info.GetName()
	}
	if auth.Audience != "" {
		claims["aud"] = auth.Audience
	}
	if auth.IncludeGroups {
		groups := info.GetGroups()
		if groups == nil {
			groups = []string{}
		}
		claims[auth.GroupsClaim] = groups
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(auth.SigningKey)
	if err != nil {
		return "", fmt.Errorf("sign upstream JWT: %w", err)
	}
	return signed, nil
}
