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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/klog/v2"

	"github.com/buttahtoast/kagent-subresources/pkg/metrics"
)

const (
	ProtocolGRPCWeb = "grpc-web"
	ProtocolConnect = "connect"
)

// Config controls proxying to the kagent controller.
type Config struct {
	UpstreamURL     *url.URL
	Protocol        string
	Auth            UpstreamAuth
	EnforceAgentSAR bool
	Authorizer      AgentAuthorizer
	Transport       http.RoundTripper
	Codec           *Codec
}

// Handler serves Agent card, chat, and Connect subresources.
type Handler struct {
	cfg   Config
	proxy *httputil.ReverseProxy
}

// NewHandler builds a proxy handler.
func NewHandler(cfg Config) (*Handler, error) {
	if cfg.UpstreamURL == nil {
		return nil, fmt.Errorf("upstream URL is required")
	}
	if cfg.Protocol == "" {
		cfg.Protocol = ProtocolGRPCWeb
	}
	if cfg.Protocol != ProtocolGRPCWeb && cfg.Protocol != ProtocolConnect {
		return nil, fmt.Errorf("unsupported upstream RPC protocol %q", cfg.Protocol)
	}
	auth, err := cfg.Auth.Normalize()
	if err != nil {
		return nil, err
	}
	cfg.Auth = auth
	if cfg.Protocol == ProtocolGRPCWeb && cfg.Codec == nil {
		codec, err := NewCodec()
		if err != nil {
			return nil, err
		}
		cfg.Codec = codec
	}
	if cfg.Transport == nil {
		cfg.Transport = http.DefaultTransport
	}
	h := &Handler{cfg: cfg}
	h.proxy = &httputil.ReverseProxy{
		FlushInterval: -1,
		Transport:     cfg.Transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = cfg.UpstreamURL.Scheme
			pr.Out.URL.Host = cfg.UpstreamURL.Host
			pr.Out.Host = cfg.UpstreamURL.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			klog.ErrorS(err, "upstream proxy error")
			writeStatus(w, http.StatusBadGateway, "upstream kagent controller is unavailable")
		},
	}
	return h, nil
}

// ServeAgent handles one namespaced Agent subresource request.
func (h *Handler) ServeAgent(w http.ResponseWriter, r *http.Request, namespace, name, subresource string) {
	rec := &statusRecorder{ResponseWriter: w, code: http.StatusOK}
	defer func() { metrics.Request(subresource, rec.code) }()

	if namespace == "" {
		namespace = request.NamespaceValue(r.Context())
	}
	if namespace == "" {
		namespace = namespaceFromRequestPath(r.URL.Path)
	}
	if !KnownSubresource(subresource) {
		writeStatus(rec, http.StatusNotFound, fmt.Sprintf("unknown subresource %q", subresource))
		return
	}
	if r.URL.Query().Get("user_id") != "" {
		writeStatus(rec, http.StatusForbidden, "query parameter user_id is not allowed")
		return
	}
	StripInboundIdentity(r)

	info, ok := request.UserFrom(r.Context())
	if !ok || info.GetName() == "" {
		writeStatus(rec, http.StatusUnauthorized, "authentication required")
		return
	}

	switch subresource {
	case SubresourceCard:
		if r.Method != http.MethodGet {
			writeStatus(rec, http.StatusMethodNotAllowed, "card requires GET")
			return
		}
		if !h.authorize(rec, r, info, namespace, name, VerbGet) {
			return
		}
		h.proxyHTTP(rec, r, info, "/agents/"+namespace+"/"+name+"/.well-known/agent-card.json")
	case SubresourceChat, SubresourceProxy:
		if r.Method != http.MethodPost {
			writeStatus(rec, http.StatusMethodNotAllowed, "chat requires POST")
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			writeStatus(rec, http.StatusBadRequest, "failed to read chat body")
			return
		}
		if err := ScopeChatJSON(namespace, name, info.GetName(), body); err != nil {
			writeScopeOrBadRequest(rec, err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		if !h.authorize(rec, r, info, namespace, name, VerbUpdate) {
			return
		}
		h.proxyHTTP(rec, r, info, "/agents/"+namespace+"/"+name)
	default:
		h.serveConnect(rec, r, info, namespace, name, subresource)
	}
}

func (h *Handler) serveConnect(w http.ResponseWriter, r *http.Request, info user.Info, namespace, name, subresource string) {
	if r.Method != http.MethodPost {
		writeStatus(w, http.StatusMethodNotAllowed, subresource+" requires POST")
		return
	}
	methodName := r.URL.Query().Get("method")
	if methodName == "" {
		writeStatus(w, http.StatusBadRequest, "query parameter method is required")
		return
	}
	method, ok := LookupMethod(subresource, methodName)
	if !ok {
		writeStatus(w, http.StatusNotFound, fmt.Sprintf("unknown method %q for %s", methodName, subresource))
		return
	}
	if IsActorOnly(method) {
		writeStatus(w, http.StatusForbidden, fmt.Sprintf("%s requires kagent actor credentials, which this API does not forward", method.FullName))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeStatus(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	scoped, err := ScopeConnectJSON(subresource, methodName, namespace, name, info.GetName(), body)
	if err != nil {
		writeScopeOrBadRequest(w, err)
		return
	}
	if !h.authorize(w, r, info, namespace, name, method.AgentVerb()) {
		return
	}
	switch h.cfg.Protocol {
	case ProtocolConnect:
		h.forwardConnect(w, r, info, method, scoped)
	default:
		h.forwardGRPCWeb(w, r, info, method, scoped)
	}
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request, info user.Info, namespace, name, verb string) bool {
	if !h.cfg.EnforceAgentSAR {
		return true
	}
	if h.cfg.Authorizer == nil {
		writeStatus(w, http.StatusInternalServerError, "agent authorization is not configured")
		return false
	}
	subj := subjectFromUser(info)
	allowed, err := h.cfg.Authorizer.Allowed(r.Context(), subj, namespace, name, verb)
	if err != nil {
		klog.ErrorS(err, "secondary SAR failed")
		writeStatus(w, http.StatusInternalServerError, "failed to authorize agent access")
		return false
	}
	if !allowed {
		writeStatus(w, http.StatusForbidden, fmt.Sprintf("user cannot %s agents.api.kagent.dev %s/%s", verb, namespace, name))
		return false
	}
	return true
}

func (h *Handler) proxyHTTP(w http.ResponseWriter, r *http.Request, info user.Info, upstreamPath string) {
	out := r.Clone(r.Context())
	out.URL = cloneURL(h.cfg.UpstreamURL)
	out.URL.Path = upstreamPath
	out.URL.RawQuery = ""
	out.Host = h.cfg.UpstreamURL.Host
	out.RequestURI = ""
	if err := ApplyUpstreamIdentity(out.Header, info, h.cfg.Auth); err != nil {
		klog.ErrorS(err, "failed to apply upstream identity")
		writeStatus(w, http.StatusInternalServerError, "failed to mint upstream identity")
		return
	}
	if out.Header.Get("A2A-Version") == "" && r.Method == http.MethodPost {
		out.Header.Set("A2A-Version", "1.0")
	}
	h.proxy.ServeHTTP(w, out)
}

func (h *Handler) forwardConnect(w http.ResponseWriter, r *http.Request, info user.Info, method Method, body []byte) {
	u := cloneURL(h.cfg.UpstreamURL)
	u.Path = method.FullName
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		writeStatus(w, http.StatusInternalServerError, "failed to build upstream request")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	if err := ApplyUpstreamIdentity(req.Header, info, h.cfg.Auth); err != nil {
		klog.ErrorS(err, "failed to apply upstream identity")
		writeStatus(w, http.StatusInternalServerError, "failed to mint upstream identity")
		return
	}
	resp, err := h.cfg.Transport.RoundTrip(req)
	if err != nil {
		writeStatus(w, http.StatusBadGateway, "upstream kagent controller is unavailable")
		return
	}
	defer resp.Body.Close()
	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (h *Handler) forwardGRPCWeb(w http.ResponseWriter, r *http.Request, info user.Info, method Method, jsonBody []byte) {
	pb, err := h.cfg.Codec.JSONToProto(method.RequestMsg, jsonBody)
	if err != nil {
		writeStatus(w, http.StatusBadRequest, err.Error())
		return
	}
	frame := EncodeGRPCWebFrame(pb)
	u := cloneURL(h.cfg.UpstreamURL)
	u.Path = method.FullName
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, u.String(), bytes.NewReader(frame))
	if err != nil {
		writeStatus(w, http.StatusInternalServerError, "failed to build upstream request")
		return
	}
	req.Header.Set("Content-Type", "application/grpc-web+proto")
	req.Header.Set("X-Grpc-Web", "1")
	req.Header.Set("Accept", "application/grpc-web+proto")
	if err := ApplyUpstreamIdentity(req.Header, info, h.cfg.Auth); err != nil {
		klog.ErrorS(err, "failed to apply upstream identity")
		writeStatus(w, http.StatusInternalServerError, "failed to mint upstream identity")
		return
	}
	resp, err := h.cfg.Transport.RoundTrip(req)
	if err != nil {
		writeStatus(w, http.StatusBadGateway, "upstream kagent controller is unavailable")
		return
	}
	defer resp.Body.Close()
	payload, grpcStatus, grpcMessage, err := DecodeGRPCWeb(resp.Body)
	if err != nil {
		writeStatus(w, http.StatusBadGateway, "invalid grpc-web response from kagent controller")
		return
	}
	if grpcStatus == 0 {
		if hs := resp.Header.Get("Grpc-Status"); hs != "" && hs != "0" {
			fmt.Sscanf(hs, "%d", &grpcStatus)
			grpcMessage = resp.Header.Get("Grpc-Message")
		}
	}
	if resp.StatusCode >= 400 && grpcStatus == 0 {
		writeStatus(w, resp.StatusCode, "upstream request failed")
		return
	}
	if grpcStatus != 0 {
		msg := grpcMessage
		if msg == "" {
			msg = fmt.Sprintf("upstream grpc status %d", grpcStatus)
		}
		writeStatus(w, grpcStatusHTTP(grpcStatus), msg)
		return
	}
	out, err := h.cfg.Codec.ProtoToJSON(method.ResponseMsg, payload)
	if err != nil {
		writeStatus(w, http.StatusBadGateway, "failed to decode upstream protobuf")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func cloneURL(u *url.URL) *url.URL {
	c := *u
	return &c
}

func copyHeader(dst, src http.Header) {
	for k, vs := range src {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

func writeScopeOrBadRequest(w http.ResponseWriter, err error) {
	if _, ok := err.(*ScopeError); ok {
		writeStatus(w, http.StatusForbidden, err.Error())
		return
	}
	writeStatus(w, http.StatusBadRequest, err.Error())
}

func writeStatus(w http.ResponseWriter, code int, message string) {
	st := &metav1.Status{
		TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"},
		Status:   metav1.StatusFailure,
		Message:  message,
		Code:     int32(code),
	}
	switch code {
	case http.StatusForbidden:
		st.Reason = metav1.StatusReasonForbidden
	case http.StatusUnauthorized:
		st.Reason = metav1.StatusReasonUnauthorized
	case http.StatusNotFound:
		st.Reason = metav1.StatusReasonNotFound
	case http.StatusBadRequest:
		st.Reason = metav1.StatusReasonBadRequest
	case http.StatusMethodNotAllowed:
		st.Reason = metav1.StatusReasonMethodNotAllowed
	default:
		st.Reason = metav1.StatusReasonInternalError
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(st)
}

type statusRecorder struct {
	http.ResponseWriter
	code        int
	wroteHeader bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.code = code
		s.wroteHeader = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wroteHeader {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
		return
	}
	_ = http.NewResponseController(s.ResponseWriter).Flush()
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func namespaceFromRequestPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "namespaces" {
			return parts[i+1]
		}
	}
	return ""
}

// ChatIsLongRunning is true for the chat stream and its /proxy alias.
// Both skip this server's request timeout and in-flight limit.
func ChatIsLongRunning(info *request.RequestInfo) bool {
	if info == nil || !info.IsResourceRequest {
		return false
	}
	return info.Subresource == SubresourceChat || info.Subresource == SubresourceProxy
}

// Ready reports whether the upstream controller's /healthz returns 2xx.
// Redirects are not followed: a 3xx to some other page is not healthy.
func (h *Handler) Ready() error {
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: h.cfg.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	u := cloneURL(h.cfg.UpstreamURL)
	u.Path = "/healthz"
	u.RawQuery = ""
	u.Fragment = ""
	resp, err := client.Get(u.String())
	if err != nil {
		return fmt.Errorf("kagent controller healthz: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("kagent controller healthz returned %s", resp.Status)
	}
	return nil
}
