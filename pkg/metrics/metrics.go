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

package metrics

import (
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/component-base/metrics/legacyregistry"
)

var (
	requests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "kagent_subresources_requests_total",
		Help: "Requests handled by the kagent subresources aggregated API.",
	}, []string{"subresource", "code"})

	sarTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "kagent_subresources_sar_total",
		Help: "Secondary SubjectAccessReview results for agents.api.kagent.dev.",
	}, []string{"result"})

	sarLatency = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "kagent_subresources_sar_duration_seconds",
		Help:    "Latency of secondary SubjectAccessReview checks.",
		Buckets: prometheus.DefBuckets,
	})
)

func init() {
	legacyregistry.RawMustRegister(requests, sarTotal, sarLatency)
}

// Request records one completed subresource request.
func Request(subresource string, code int) {
	requests.WithLabelValues(subresource, strconv.Itoa(code)).Inc()
}

// SAR records a secondary authorization decision. result is allow, deny, cache, or error.
func SAR(result string, d time.Duration) {
	sarTotal.WithLabelValues(result).Inc()
	if result != "cache" {
		sarLatency.Observe(d.Seconds())
	}
}
