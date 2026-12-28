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
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	authzv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/client-go/kubernetes"

	"github.com/buttahtoast/kagent-subresources/pkg/metrics"
)

const sarCacheMaxEntries = 4096

// Subject is the authenticated Kubernetes caller.
type Subject struct {
	Name   string
	UID    string
	Groups []string
	Extra  map[string]authzv1.ExtraValue
}

// AgentAuthorizer checks get/update on agents.api.kagent.dev.
type AgentAuthorizer interface {
	Allowed(ctx context.Context, subj Subject, namespace, name, verb string) (bool, error)
}

// SARClient performs SubjectAccessReviews against the Kubernetes API.
type SARClient struct {
	Client kubernetes.Interface
}

func (c *SARClient) Allowed(ctx context.Context, subj Subject, namespace, name, verb string) (bool, error) {
	if c == nil || c.Client == nil {
		return false, fmt.Errorf("subject access review client is not configured")
	}
	sar := &authzv1.SubjectAccessReview{
		Spec: authzv1.SubjectAccessReviewSpec{
			User:   subj.Name,
			UID:    subj.UID,
			Groups: subj.Groups,
			Extra:  subj.Extra,
			ResourceAttributes: &authzv1.ResourceAttributes{
				Namespace: namespace,
				Verb:      verb,
				Group:     "api.kagent.dev",
				Version:   "v1alpha3",
				Resource:  "agents",
				Name:      name,
			},
		},
	}
	out, err := c.Client.AuthorizationV1().SubjectAccessReviews().Create(ctx, sar, metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	return out.Status.Allowed, nil
}

type cacheEntry struct {
	allowed bool
	expiry  time.Time
}

// CachingAuthorizer caches SAR decisions by user, uid, groups, extra,
// namespace, name, and verb.
type CachingAuthorizer struct {
	Inner AgentAuthorizer
	TTL   time.Duration

	mu    sync.Mutex
	cache map[string]cacheEntry
	now   func() time.Time
	max   int
}

func NewCachingAuthorizer(inner AgentAuthorizer, ttl time.Duration) *CachingAuthorizer {
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &CachingAuthorizer{
		Inner: inner,
		TTL:   ttl,
		cache: map[string]cacheEntry{},
		now:   time.Now,
		max:   sarCacheMaxEntries,
	}
}

func subjectFromUser(info user.Info) Subject {
	subj := Subject{Name: info.GetName(), UID: info.GetUID(), Groups: info.GetGroups()}
	extra := info.GetExtra()
	if len(extra) == 0 {
		return subj
	}
	subj.Extra = make(map[string]authzv1.ExtraValue, len(extra))
	for k, v := range extra {
		subj.Extra[k] = append(authzv1.ExtraValue(nil), v...)
	}
	return subj
}

func (c *CachingAuthorizer) Allowed(ctx context.Context, subj Subject, namespace, name, verb string) (bool, error) {
	key := cacheKey(subj, namespace, name, verb)
	now := c.now()
	c.mu.Lock()
	if ent, ok := c.cache[key]; ok {
		if now.Before(ent.expiry) {
			allowed := ent.allowed
			c.mu.Unlock()
			metrics.SAR("cache", 0)
			return allowed, nil
		}
		delete(c.cache, key)
	}
	c.mu.Unlock()

	start := time.Now()
	allowed, err := c.Inner.Allowed(ctx, subj, namespace, name, verb)
	elapsed := time.Since(start)
	if err != nil {
		metrics.SAR("error", elapsed)
		return false, err
	}
	if allowed {
		metrics.SAR("allow", elapsed)
	} else {
		metrics.SAR("deny", elapsed)
	}

	c.store(key, allowed)
	return allowed, nil
}

func (c *CachingAuthorizer) store(key string, allowed bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evictExpiredLocked(now)
	limit := c.max
	if limit <= 0 {
		limit = sarCacheMaxEntries
	}
	if _, ok := c.cache[key]; !ok {
		for len(c.cache) >= limit {
			if !c.dropSoonestLocked() {
				break
			}
		}
	}
	c.cache[key] = cacheEntry{allowed: allowed, expiry: now.Add(c.TTL)}
}

func (c *CachingAuthorizer) evictExpiredLocked(now time.Time) {
	for key, ent := range c.cache {
		if !now.Before(ent.expiry) {
			delete(c.cache, key)
		}
	}
}

func (c *CachingAuthorizer) dropSoonestLocked() bool {
	var oldestKey string
	var oldest time.Time
	found := false
	for key, ent := range c.cache {
		if !found || ent.expiry.Before(oldest) {
			oldestKey = key
			oldest = ent.expiry
			found = true
		}
	}
	if !found {
		return false
	}
	delete(c.cache, oldestKey)
	return true
}

// cacheKey length-prefixes every field so a comma or separator inside a
// group name or extra value cannot alias a different set.
func cacheKey(subj Subject, namespace, name, verb string) string {
	var b []byte
	write := func(s string) {
		b = strconv.AppendInt(b, int64(len(s)), 10)
		b = append(b, ':')
		b = append(b, s...)
		b = append(b, 0)
	}
	write(subj.Name)
	write(subj.UID)
	groups := append([]string(nil), subj.Groups...)
	sort.Strings(groups)
	for _, g := range groups {
		write(g)
	}
	b = append(b, 1)
	if len(subj.Extra) > 0 {
		keys := make([]string, 0, len(subj.Extra))
		for k := range subj.Extra {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			write(k)
			vals := append([]string(nil), subj.Extra[k]...)
			sort.Strings(vals)
			for _, v := range vals {
				write(v)
			}
		}
	}
	write(namespace)
	write(name)
	write(verb)
	return string(b)
}
