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
	"testing"
)

func TestApplyUpstreamIdentityOverwritesClientHeaders(t *testing.T) {
	h := make(http.Header)
	h.Set("Authorization", "Bearer client")
	h.Set("X-User-Id", "spoofed")
	h.Set("Impersonate-User", "admin")
	ApplyUpstreamIdentity(h, "alice")
	if h.Get("X-User-Id") != "alice" {
		t.Fatalf("X-User-Id = %s", h.Get("X-User-Id"))
	}
	if h.Get("Authorization") != "" || h.Get("Impersonate-User") != "" {
		t.Fatalf("client identity headers were forwarded: %v", h)
	}
}
