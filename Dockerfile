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

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN arch="${TARGETARCH:-$(go env GOARCH)}" && \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o /out/kagent-subresources-apiserver ./cmd/kagent-subresources-apiserver

FROM gcr.io/distroless/static-debian12:nonroot
ARG IMAGE_SOURCE=https://github.com/buttahtoast/kagent-subresources
ARG IMAGE_VERSION=dev
LABEL org.opencontainers.image.source="${IMAGE_SOURCE}"
LABEL org.opencontainers.image.version="${IMAGE_VERSION}"
LABEL org.opencontainers.image.title="kagent-subresources-apiserver"
LABEL org.opencontainers.image.description="Aggregated API server for kagent Agent subresources"
LABEL org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/kagent-subresources-apiserver /kagent-subresources-apiserver
USER nonroot:nonroot
EXPOSE 6443
ENTRYPOINT ["/kagent-subresources-apiserver"]
