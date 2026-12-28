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

package apiserver

import (
	"net/http"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apiserver/pkg/registry/rest"
	genericapiserver "k8s.io/apiserver/pkg/server"

	"github.com/buttahtoast/kagent-subresources/pkg/apis/subresources"
	"github.com/buttahtoast/kagent-subresources/pkg/apis/subresources/install"
	"github.com/buttahtoast/kagent-subresources/pkg/proxy"
	agentstorage "github.com/buttahtoast/kagent-subresources/pkg/registry/agent"
)

var (
	// Scheme is the runtime scheme for this API server.
	Scheme = runtime.NewScheme()
	// Codecs provides serializers for this API server.
	Codecs = serializer.NewCodecFactory(Scheme)
)

func init() {
	install.Install(Scheme)
	metav1.AddToGroupVersion(Scheme, schema.GroupVersion{Version: "v1"})
	unversioned := schema.GroupVersion{Group: "", Version: "v1"}
	Scheme.AddUnversionedTypes(unversioned,
		&metav1.Status{},
		&metav1.APIVersions{},
		&metav1.APIGroupList{},
		&metav1.APIGroup{},
		&metav1.APIResourceList{},
	)
}

// ExtraConfig holds proxy configuration.
type ExtraConfig struct {
	Handler *proxy.Handler
}

// Config is the completed generic config plus extras.
type Config struct {
	GenericConfig *genericapiserver.Config
	ExtraConfig   ExtraConfig
}

// SubresourcesServer is the aggregated API server.
type SubresourcesServer struct {
	GenericAPIServer *genericapiserver.GenericAPIServer
}

type completedConfig struct {
	GenericConfig genericapiserver.CompletedConfig
	ExtraConfig   ExtraConfig
}

// CompletedConfig is a finished Config.
type CompletedConfig struct {
	*completedConfig
}

// Complete fills defaults.
func (cfg *Config) Complete() CompletedConfig {
	return CompletedConfig{&completedConfig{
		GenericConfig: cfg.GenericConfig.Complete(nil),
		ExtraConfig:   cfg.ExtraConfig,
	}}
}

// New constructs the aggregated API server.
func (c completedConfig) New() (*SubresourcesServer, error) {
	genericServer, err := c.GenericConfig.New("kagent-subresources-apiserver", genericapiserver.NewEmptyDelegate())
	if err != nil {
		return nil, err
	}
	s := &SubresourcesServer{GenericAPIServer: genericServer}

	apiGroupInfo := genericapiserver.NewDefaultAPIGroupInfo(subresources.GroupName, Scheme, metav1.ParameterCodec, Codecs)
	storage := map[string]rest.Storage{}
	storage["agents"] = agentstorage.NewREST()
	for _, sub := range []string{
		proxy.SubresourceCard,
		proxy.SubresourceChat,
		proxy.SubresourceProxy,
		proxy.SubresourceSessions,
		proxy.SubresourceTasks,
		proxy.SubresourceMemories,
		proxy.SubresourceScheduledRuns,
		proxy.SubresourceSandboxes,
		proxy.SubresourceCheckpoints,
	} {
		storage["agents/"+sub] = agentstorage.NewConnectREST(sub, c.ExtraConfig.Handler)
	}
	apiGroupInfo.VersionedResourcesStorageMap["v1alpha3"] = storage
	if err := s.GenericAPIServer.InstallAPIGroup(&apiGroupInfo); err != nil {
		return nil, err
	}

	if c.ExtraConfig.Handler != nil {
		_ = s.GenericAPIServer.AddReadyzChecks(readyChecker{h: c.ExtraConfig.Handler})
	}
	return s, nil
}

type readyChecker struct{ h *proxy.Handler }

func (r readyChecker) Name() string { return "kagent-controller" }
func (r readyChecker) Check(_ *http.Request) error {
	return r.h.Ready()
}
