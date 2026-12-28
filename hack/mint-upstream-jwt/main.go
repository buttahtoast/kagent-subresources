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

// mint-upstream-jwt prints one trusted-proxy JWT for authenticator checks.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/buttahtoast/kagent-subresources/pkg/proxy"
	"k8s.io/apiserver/pkg/authentication/user"
)

func main() {
	username := flag.String("user", "alice@example.com", "Kubernetes username to encode")
	claim := flag.String("claim", "email", "JWT user claim")
	groups := flag.String("groups", "", "comma-separated groups")
	flag.Parse()

	var groupList []string
	if *groups != "" {
		groupList = strings.Split(*groups, ",")
	}
	token, err := proxy.MintUpstreamJWT(&user.DefaultInfo{Name: *username, Groups: groupList}, proxy.UpstreamAuth{
		Mode:          proxy.AuthModeTrustedProxy,
		UserClaim:     *claim,
		IncludeGroups: len(groupList) > 0,
		GroupsClaim:   "groups",
		Issuer:        "kagent-subresources",
		TTL:           15 * time.Minute,
		SigningKey:    []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(token)
}
