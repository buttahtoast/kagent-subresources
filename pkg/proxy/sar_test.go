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
	"context"
	"sync/atomic"
	"testing"
	"time"

	authzv1 "k8s.io/api/authorization/v1"
)

type fakeAuth struct {
	allowed bool
	calls   atomic.Int32
}

func (f *fakeAuth) Allowed(ctx context.Context, subj Subject, namespace, name, verb string) (bool, error) {
	f.calls.Add(1)
	return f.allowed, nil
}

func TestCachingAuthorizerCachesByKey(t *testing.T) {
	inner := &fakeAuth{allowed: true}
	c := NewCachingAuthorizer(inner, time.Minute)
	subj := Subject{Name: "alice", Groups: []string{"dev", "eng"}}
	ok, err := c.Allowed(context.Background(), subj, "ns", "agent", "get")
	if err != nil || !ok {
		t.Fatalf("first call: allowed=%v err=%v", ok, err)
	}
	ok, err = c.Allowed(context.Background(), Subject{Name: "alice", Groups: []string{"eng", "dev"}}, "ns", "agent", "get")
	if err != nil || !ok {
		t.Fatalf("cached call: allowed=%v err=%v", ok, err)
	}
	if inner.calls.Load() != 1 {
		t.Fatalf("expected 1 inner call, got %d", inner.calls.Load())
	}
	_, _ = c.Allowed(context.Background(), subj, "ns", "agent", "update")
	if inner.calls.Load() != 2 {
		t.Fatalf("verb change should miss cache, calls=%d", inner.calls.Load())
	}
}

func TestCachingAuthorizerGroupCommaDoesNotAlias(t *testing.T) {
	inner := &fakeAuth{allowed: true}
	c := NewCachingAuthorizer(inner, time.Minute)
	_, err := c.Allowed(context.Background(), Subject{Name: "alice", Groups: []string{"platform,admin"}}, "ns", "agent", "get")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Allowed(context.Background(), Subject{Name: "alice", Groups: []string{"platform", "admin"}}, "ns", "agent", "get")
	if err != nil {
		t.Fatal(err)
	}
	if inner.calls.Load() != 2 {
		t.Fatalf("comma in a group name aliased two sets, calls=%d", inner.calls.Load())
	}
}

func TestCachingAuthorizerExtraMisses(t *testing.T) {
	inner := &fakeAuth{allowed: true}
	c := NewCachingAuthorizer(inner, time.Minute)
	base := Subject{Name: "alice"}
	withExtra := Subject{Name: "alice", Extra: map[string]authzv1.ExtraValue{
		"authentication.kubernetes.io/credential-id": {"one"},
	}}
	if _, err := c.Allowed(context.Background(), base, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Allowed(context.Background(), withExtra, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if inner.calls.Load() != 2 {
		t.Fatalf("extra should miss, calls=%d", inner.calls.Load())
	}
}

func TestCachingAuthorizerExpires(t *testing.T) {
	now := time.Now()
	inner := &fakeAuth{allowed: true}
	c := NewCachingAuthorizer(inner, time.Second)
	c.now = func() time.Time { return now }
	if _, err := c.Allowed(context.Background(), Subject{Name: "a"}, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Allowed(context.Background(), Subject{Name: "a"}, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if inner.calls.Load() != 1 {
		t.Fatalf("fresh entry should hit, calls=%d", inner.calls.Load())
	}
	now = now.Add(2 * time.Second)
	if _, err := c.Allowed(context.Background(), Subject{Name: "a"}, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if inner.calls.Load() != 2 {
		t.Fatalf("expired entry should miss, calls=%d", inner.calls.Load())
	}
}

func TestCachingAuthorizerCaps(t *testing.T) {
	inner := &fakeAuth{allowed: true}
	c := NewCachingAuthorizer(inner, time.Minute)
	c.max = 1
	if _, err := c.Allowed(context.Background(), Subject{Name: "a"}, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Allowed(context.Background(), Subject{Name: "b"}, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Allowed(context.Background(), Subject{Name: "a"}, "ns", "agent", "get"); err != nil {
		t.Fatal(err)
	}
	if inner.calls.Load() != 3 {
		t.Fatalf("cap should evict a, calls=%d", inner.calls.Load())
	}
}

func TestCachingAuthorizerDeny(t *testing.T) {
	inner := &fakeAuth{allowed: false}
	c := NewCachingAuthorizer(inner, time.Minute)
	ok, err := c.Allowed(context.Background(), Subject{Name: "bob"}, "ns", "agent", "get")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected deny")
	}
}
