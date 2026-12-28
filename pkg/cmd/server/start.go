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

package server

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/buttahtoast/kagent-subresources/pkg/apiserver"
	generatedopenapi "github.com/buttahtoast/kagent-subresources/pkg/generated/openapi"
	"github.com/buttahtoast/kagent-subresources/pkg/proxy"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apiserver/pkg/endpoints/openapi"
	apirequest "k8s.io/apiserver/pkg/endpoints/request"
	"k8s.io/apiserver/pkg/server"
	genericfilters "k8s.io/apiserver/pkg/server/filters"
	genericoptions "k8s.io/apiserver/pkg/server/options"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Options holds process flags.
type Options struct {
	SecureServing   *genericoptions.SecureServingOptionsWithLoopback
	Authentication  *genericoptions.DelegatingAuthenticationOptions
	Authorization   *genericoptions.DelegatingAuthorizationOptions
	Audit           *genericoptions.AuditOptions
	Features        *genericoptions.FeatureOptions
	ServerRun       *genericoptions.ServerRunOptions
	ControllerURL     string
	RPCProtocol       string
	AuthMode          string
	JWTUserClaim      string
	JWTIncludeGroups  bool
	JWTGroupsClaim    string
	JWTIssuer         string
	JWTAudience       string
	JWTTTL            time.Duration
	JWTSigningKeyFile string
	EnforceAgentSAR   bool
	SARCacheTTL       time.Duration
	Kubeconfig        string
}

// NewOptions returns defaults.
func NewOptions() *Options {
	return &Options{
		ServerRun:       genericoptions.NewServerRunOptions(),
		SecureServing:   genericoptions.NewSecureServingOptions().WithLoopback(),
		Authentication:  genericoptions.NewDelegatingAuthenticationOptions(),
		Authorization:   genericoptions.NewDelegatingAuthorizationOptions(),
		Audit:           genericoptions.NewAuditOptions(),
		Features:        genericoptions.NewFeatureOptions(),
		ControllerURL:   "http://kagent-controller:8083",
		RPCProtocol:     proxy.ProtocolGRPCWeb,
		AuthMode:        proxy.AuthModeInsecure,
		JWTUserClaim:    "sub",
		JWTGroupsClaim:  "groups",
		JWTIssuer:       "kagent-subresources",
		JWTTTL:          15 * time.Minute,
		EnforceAgentSAR: true,
		SARCacheTTL:     30 * time.Second,
	}
}

// NewCommandStartServer returns the cobra command.
func NewCommandStartServer(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "kagent-subresources-apiserver",
		Short: "Launch the subresources.kagent.dev aggregated API server",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.Validate(); err != nil {
				return err
			}
			return opts.Run(cmd)
		},
	}
	flags := cmd.Flags()
	opts.ServerRun.AddUniversalFlags(flags)
	opts.SecureServing.AddFlags(flags)
	opts.Authentication.AddFlags(flags)
	opts.Authorization.AddFlags(flags)
	opts.Audit.AddFlags(flags)
	opts.Features.AddFlags(flags)
	flags.StringVar(&opts.ControllerURL, "kagent-controller-url", opts.ControllerURL, "Base URL of the kagent controller HTTP/gRPC-Web listener")
	flags.StringVar(&opts.RPCProtocol, "upstream-rpc-protocol", opts.RPCProtocol, "Upstream runtime protocol: grpc-web (kagent 1.0.3 and 1.1.1) or connect (Connect JSON)")
	flags.StringVar(&opts.AuthMode, "upstream-auth-mode", opts.AuthMode, "Upstream kagent auth mode: insecure (X-User-Id) or trusted-proxy (mint a Bearer JWT)")
	flags.StringVar(&opts.JWTUserClaim, "upstream-jwt-user-claim", opts.JWTUserClaim, "JWT claim that carries the Kubernetes username in trusted-proxy mode. Match kagent server.auth.userIdClaim")
	flags.BoolVar(&opts.JWTIncludeGroups, "upstream-jwt-include-groups", opts.JWTIncludeGroups, "Include the authenticated user's Kubernetes groups in the minted JWT")
	flags.StringVar(&opts.JWTGroupsClaim, "upstream-jwt-groups-claim", opts.JWTGroupsClaim, "JWT claim used when --upstream-jwt-include-groups is true")
	flags.StringVar(&opts.JWTIssuer, "upstream-jwt-issuer", opts.JWTIssuer, "iss claim written into minted trusted-proxy JWTs")
	flags.StringVar(&opts.JWTAudience, "upstream-jwt-audience", opts.JWTAudience, "Optional aud claim written into minted trusted-proxy JWTs")
	flags.DurationVar(&opts.JWTTTL, "upstream-jwt-ttl", opts.JWTTTL, "Lifetime of each minted trusted-proxy JWT. Chat streams that outlive this TTL can fail when kagent later forwards the credential")
	flags.StringVar(&opts.JWTSigningKeyFile, "upstream-jwt-signing-key-file", opts.JWTSigningKeyFile, "File containing the HMAC key used to sign trusted-proxy JWTs")
	flags.BoolVar(&opts.EnforceAgentSAR, "enforce-agent-sar", opts.EnforceAgentSAR, "Require get (reads) or update (writes) on agents.api.kagent.dev. Only CreateSession, ListSessions, CreateScheduledRun, and memory List/Delete carry an agent key; other methods are checked against the Agent in the URL. The reader ClusterRole grants create on POST subresources only while this is true")
	flags.DurationVar(&opts.SARCacheTTL, "agent-sar-cache-ttl", opts.SARCacheTTL, "TTL for secondary SubjectAccessReview decisions")
	flags.StringVar(&opts.Kubeconfig, "kubeconfig", opts.Kubeconfig, "Path to kubeconfig used for SAR and delegated auth clients; empty uses in-cluster config")
	return cmd
}

// Validate checks flag values.
func (o *Options) Validate() error {
	if _, err := url.Parse(o.ControllerURL); err != nil {
		return fmt.Errorf("invalid --kagent-controller-url: %w", err)
	}
	if o.RPCProtocol != proxy.ProtocolGRPCWeb && o.RPCProtocol != proxy.ProtocolConnect {
		return fmt.Errorf("--upstream-rpc-protocol must be grpc-web or connect")
	}
	if o.AuthMode != proxy.AuthModeInsecure && o.AuthMode != proxy.AuthModeTrustedProxy {
		return fmt.Errorf("--upstream-auth-mode must be insecure or trusted-proxy")
	}
	if o.AuthMode == proxy.AuthModeTrustedProxy {
		if o.JWTSigningKeyFile == "" {
			return fmt.Errorf("--upstream-jwt-signing-key-file is required in trusted-proxy mode")
		}
		if o.JWTTTL <= 0 {
			return fmt.Errorf("--upstream-jwt-ttl must be positive")
		}
		if o.JWTUserClaim == "" {
			return fmt.Errorf("--upstream-jwt-user-claim must not be empty")
		}
	}
	return nil
}

// Run starts the server.
func (o *Options) Run(cmd *cobra.Command) error {
	if err := o.SecureServing.MaybeDefaultWithSelfSignedCerts("localhost", nil, []net.IP{net.ParseIP("127.0.0.1")}); err != nil {
		return fmt.Errorf("create self-signed certificates: %w", err)
	}

	if err := o.ServerRun.ComponentGlobalsRegistry.Set(); err != nil {
		return err
	}

	serverConfig := server.NewConfig(apiserver.Codecs)
	namer := openapi.NewDefinitionNamer(apiserver.Scheme)
	serverConfig.OpenAPIConfig = server.DefaultOpenAPIConfig(generatedopenapi.GetOpenAPIDefinitions, namer)
	serverConfig.OpenAPIConfig.Info.Title = "kagent-subresources"
	serverConfig.OpenAPIConfig.Info.Version = "v1alpha3"
	serverConfig.OpenAPIV3Config = server.DefaultOpenAPIV3Config(generatedopenapi.GetOpenAPIDefinitions, namer)
	serverConfig.OpenAPIV3Config.Info.Title = "kagent-subresources"
	serverConfig.OpenAPIV3Config.Info.Version = "v1alpha3"
	if err := o.ServerRun.ApplyTo(serverConfig); err != nil {
		return err
	}
	// Chat is not one of the default long-running verbs, so the 60s request
	// timeout and the mutating in-flight limit would cut an SSE stream.
	// kube-apiserver in front of this process still times out /chat; /proxy
	// is the same stream under a subresource name that hop already exempts.
	serverConfig.LongRunningFunc = longRunningRequest()
	if err := o.SecureServing.ApplyTo(&serverConfig.SecureServing, &serverConfig.LoopbackClientConfig); err != nil {
		return err
	}
	if err := o.Authentication.ApplyTo(&serverConfig.Authentication, serverConfig.SecureServing, nil); err != nil {
		return err
	}
	if err := o.Authorization.ApplyTo(&serverConfig.Authorization); err != nil {
		return err
	}
	if err := o.Audit.ApplyTo(serverConfig); err != nil {
		return err
	}

	upstream, err := url.Parse(o.ControllerURL)
	if err != nil {
		return err
	}

	var authorizer proxy.AgentAuthorizer
	if o.EnforceAgentSAR {
		kube, err := kubeClient(o.Kubeconfig)
		if err != nil {
			return err
		}
		authorizer = proxy.NewCachingAuthorizer(&proxy.SARClient{Client: kube}, o.SARCacheTTL)
	}

	auth := proxy.UpstreamAuth{
		Mode:          o.AuthMode,
		UserClaim:     o.JWTUserClaim,
		IncludeGroups: o.JWTIncludeGroups,
		GroupsClaim:   o.JWTGroupsClaim,
		Issuer:        o.JWTIssuer,
		Audience:      o.JWTAudience,
		TTL:           o.JWTTTL,
	}
	if o.AuthMode == proxy.AuthModeTrustedProxy {
		key, err := proxy.LoadSigningKey(o.JWTSigningKeyFile)
		if err != nil {
			return fmt.Errorf("load --upstream-jwt-signing-key-file: %w", err)
		}
		auth.SigningKey = key
	}

	handler, err := proxy.NewHandler(proxy.Config{
		UpstreamURL:     upstream,
		Protocol:        o.RPCProtocol,
		Auth:            auth,
		EnforceAgentSAR: o.EnforceAgentSAR,
		Authorizer:      authorizer,
	})
	if err != nil {
		return err
	}

	cfg := &apiserver.Config{
		GenericConfig: serverConfig,
		ExtraConfig:   apiserver.ExtraConfig{Handler: handler},
	}
	completed := cfg.Complete()
	s, err := completed.New()
	if err != nil {
		return err
	}
	return s.GenericAPIServer.PrepareRun().RunWithContext(cmd.Context())
}

func kubeClient(kubeconfig string) (kubernetes.Interface, error) {
	var (
		cfg *rest.Config
		err error
	)
	if kubeconfig != "" {
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
	} else {
		cfg, err = rest.InClusterConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("build kubernetes client: %w", err)
	}
	// client-go defaults to 5 QPS / 10 burst. A cache-miss storm would sit
	// on that limiter until the request deadline. Match delegated auth.
	cfg.QPS = 200
	cfg.Burst = 400
	return kubernetes.NewForConfig(cfg)
}

func longRunningRequest() apirequest.LongRunningRequestCheck {
	watch := genericfilters.BasicLongRunningRequestCheck(sets.NewString("watch"), sets.NewString())
	return func(r *http.Request, info *apirequest.RequestInfo) bool {
		if proxy.ChatIsLongRunning(info) {
			return true
		}
		if info == nil {
			return false
		}
		return watch(r, info)
	}
}
