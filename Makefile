# Copyright 2026.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

SHELL := /bin/bash
GO ?= go
GOBIN ?= $(shell $(GO) env GOPATH)/bin
IMAGE ?= kagent-subresources-apiserver:dev
MOCK_IMAGE ?= mock-kagent-controller:dev
CHART ?= charts/kagent-subresources
PROTOC ?= protoc
GOOGLEAPIS ?= /tmp/googleapis
PROTOBUF_INCLUDE ?= /usr/include
PROTOVALIDATE ?= /tmp/protovalidate/proto/protovalidate

.PHONY: all build test vet fmt generate docker helm-lint helm-template helm-label-check kind-e2e verify-kagent-authn

all: test vet build

build:
	$(GO) build -o bin/kagent-subresources-apiserver ./cmd/kagent-subresources-apiserver
	$(GO) build -o bin/mock-kagent-controller ./cmd/mock-kagent-controller

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

generate:
	openapi-gen \
		--output-dir . \
		--output-pkg github.com/buttahtoast/kagent-subresources/pkg/generated/openapi \
		--output-file zz_generated.openapi.go \
		--go-header-file hack/boilerplate.go.txt \
		--output-model-name-file zz_generated.model_name.go \
		--readonly-pkg k8s.io/apimachinery/pkg/apis/meta/v1 \
		--readonly-pkg k8s.io/apimachinery/pkg/runtime \
		--readonly-pkg k8s.io/apimachinery/pkg/version \
		k8s.io/apimachinery/pkg/apis/meta/v1 \
		k8s.io/apimachinery/pkg/runtime \
		k8s.io/apimachinery/pkg/version \
		github.com/buttahtoast/kagent-subresources/pkg/apis/subresources/v1alpha3
	mkdir -p pkg/generated/openapi
	mv zz_generated.openapi.go pkg/generated/openapi/zz_generated.openapi.go
	$(PROTOC) \
		-I proto \
		-I $(GOOGLEAPIS) \
		-I $(PROTOBUF_INCLUDE) \
		-I $(PROTOVALIDATE) \
		--include_imports \
		--descriptor_set_out=pkg/proxy/kagent.protoset \
		proto/kagent/api/v1/sessions.proto \
		proto/kagent/api/v1/checkpoints.proto \
		proto/kagent/api/v1/scheduled_runs.proto \
		proto/kagent/api/v1/sandboxes.proto \
		proto/kagent/runtime/v1/memory.proto \
		proto/kagent/runtime/v1/task_store.proto

docker:
	docker build -t $(IMAGE) -f Dockerfile .
	docker build -t $(MOCK_IMAGE) -f Dockerfile.mock .

helm-lint:
	helm lint $(CHART)

helm-template:
	helm template kagent-subresources $(CHART)

helm-label-check:
	./hack/verify-helm-labels.sh

kind-e2e:
	./hack/kind-e2e.sh

verify-kagent-authn:
	./hack/verify-kagent-authn.sh
