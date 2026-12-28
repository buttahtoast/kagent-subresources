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

package agent

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/registry/rest"

	"github.com/buttahtoast/kagent-subresources/pkg/apis/subresources/v1alpha3"
	"github.com/buttahtoast/kagent-subresources/pkg/proxy"
)

// REST implements the parent agents resource. Canonical Agent objects are
// stored by api.kagent.dev; this storage exists so subresource discovery works.
type REST struct{}

var (
	_ rest.Storage   = &REST{}
	_ rest.Scoper    = &REST{}
	_ rest.Getter    = &REST{}
	_ rest.Lister    = &REST{}
	_ rest.SingularNameProvider = &REST{}
)

// NewREST returns parent Agent storage.
func NewREST() *REST { return &REST{} }

func (r *REST) New() runtime.Object     { return &v1alpha3.Agent{} }
func (r *REST) NewList() runtime.Object { return &v1alpha3.AgentList{} }
func (r *REST) Destroy()                {}
func (r *REST) NamespaceScoped() bool   { return true }
func (r *REST) GetSingularName() string { return "agent" }

func (r *REST) Get(ctx context.Context, name string, options *metav1.GetOptions) (runtime.Object, error) {
	return nil, errors.NewNotFound(v1alpha3.Resource("agents"), name)
}

func (r *REST) List(ctx context.Context, options *metainternalversion.ListOptions) (runtime.Object, error) {
	return &v1alpha3.AgentList{}, nil
}

func (r *REST) ConvertToTable(ctx context.Context, object runtime.Object, tableOptions runtime.Object) (*metav1.Table, error) {
	return rest.NewDefaultTableConvertor(v1alpha3.Resource("agents")).ConvertToTable(ctx, object, tableOptions)
}

// ConnectREST proxies one Agent subresource.
type ConnectREST struct {
	subresource string
	handler     *proxy.Handler
}

var (
	_ rest.Storage   = &ConnectREST{}
	_ rest.Scoper    = &ConnectREST{}
	_ rest.Connecter = &ConnectREST{}
)

// NewConnectREST returns Connect storage for one subresource.
func NewConnectREST(subresource string, handler *proxy.Handler) *ConnectREST {
	return &ConnectREST{subresource: subresource, handler: handler}
}

func (c *ConnectREST) New() runtime.Object   { return &v1alpha3.Agent{} }
func (c *ConnectREST) Destroy()              {}
func (c *ConnectREST) NamespaceScoped() bool { return true }

func (c *ConnectREST) ConnectMethods() []string {
	if c.subresource == proxy.SubresourceCard {
		return []string{http.MethodGet}
	}
	return []string{http.MethodPost}
}

func (c *ConnectREST) NewConnectOptions() (runtime.Object, bool, string) {
	return nil, false, ""
}

func (c *ConnectREST) Connect(ctx context.Context, name string, options runtime.Object, responder rest.Responder) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ns := request.NamespaceValue(req.Context())
		agentName := name
		if agentName == "" {
			agentName = agentNameFromPath(req.URL.Path)
		}
		if ns == "" {
			ns = namespaceFromPath(req.URL.Path)
		}
		c.handler.ServeAgent(w, req, ns, agentName, c.subresource)
	}), nil
}

func agentNameFromPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "agents" {
			return parts[i+1]
		}
	}
	return ""
}

func namespaceFromPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "namespaces" {
			return parts[i+1]
		}
	}
	return ""
}

// ConnectMethodsHelp is unused; kept to document allowed verbs.
func ConnectMethodsHelp(subresource string) string {
	return fmt.Sprintf("agents/%s", subresource)
}
