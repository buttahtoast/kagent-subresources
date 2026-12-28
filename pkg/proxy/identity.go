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
	"net/http"
	"strings"
)

// ApplyUpstreamIdentity strips client-controlled identity headers and sets the
// kagent 1.0.3 insecure identity header to the verified Kubernetes username.
func ApplyUpstreamIdentity(h http.Header, username string) {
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
	if username != "" {
		h.Set("X-User-Id", username)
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
