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
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	_ "embed"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

//go:embed kagent.protoset
var kagentProtoset []byte

// Codec converts Connect JSON to protobuf using the embedded kagent descriptors.
type Codec struct {
	files *protoregistry.Files
}

// NewCodec loads the embedded kagent descriptor set.
func NewCodec() (*Codec, error) {
	fds := &descriptorpb.FileDescriptorSet{}
	if err := proto.Unmarshal(kagentProtoset, fds); err != nil {
		return nil, fmt.Errorf("unmarshal kagent protoset: %w", err)
	}
	files, err := protodesc.NewFiles(fds)
	if err != nil {
		return nil, fmt.Errorf("load kagent descriptors: %w", err)
	}
	return &Codec{files: files}, nil
}

func (c *Codec) message(name string) (protoreflect.MessageDescriptor, error) {
	d, err := c.files.FindDescriptorByName(protoreflect.FullName(name))
	if err != nil {
		return nil, err
	}
	md, ok := d.(protoreflect.MessageDescriptor)
	if !ok {
		return nil, fmt.Errorf("%s is not a message", name)
	}
	return md, nil
}

// JSONToProto converts proto JSON to protobuf bytes.
func (c *Codec) JSONToProto(msgName string, jsonBody []byte) ([]byte, error) {
	md, err := c.message(msgName)
	if err != nil {
		return nil, err
	}
	msg := dynamicpb.NewMessage(md)
	opts := protojson.UnmarshalOptions{DiscardUnknown: false}
	if err := opts.Unmarshal(jsonBody, msg); err != nil {
		return nil, fmt.Errorf("decode %s: %w", msgName, err)
	}
	return proto.Marshal(msg)
}

// ProtoToJSON converts protobuf bytes to proto JSON.
func (c *Codec) ProtoToJSON(msgName string, raw []byte) ([]byte, error) {
	md, err := c.message(msgName)
	if err != nil {
		return nil, err
	}
	msg := dynamicpb.NewMessage(md)
	if err := proto.Unmarshal(raw, msg); err != nil {
		return nil, fmt.Errorf("unmarshal %s: %w", msgName, err)
	}
	return protojson.MarshalOptions{EmitUnpopulated: false, UseProtoNames: false}.Marshal(msg)
}

const (
	grpcWebDataFlag    = 0x00
	grpcWebTrailerFlag = 0x80
)

// EncodeGRPCWebFrame wraps a protobuf payload in a gRPC-Web data frame.
func EncodeGRPCWebFrame(payload []byte) []byte {
	buf := make([]byte, 5+len(payload))
	buf[0] = grpcWebDataFlag
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(payload)))
	copy(buf[5:], payload)
	return buf
}

// DecodeGRPCWeb reads gRPC-Web data and trailer frames.
func DecodeGRPCWeb(r io.Reader) (payload []byte, grpcStatus int, grpcMessage string, err error) {
	grpcStatus = 0
	for {
		hdr := make([]byte, 5)
		_, err = io.ReadFull(r, hdr)
		if err == io.EOF {
			return payload, grpcStatus, grpcMessage, nil
		}
		if err != nil {
			return nil, 0, "", err
		}
		flag := hdr[0]
		n := binary.BigEndian.Uint32(hdr[1:5])
		body := make([]byte, n)
		if _, err = io.ReadFull(r, body); err != nil {
			return nil, 0, "", err
		}
		switch flag {
		case grpcWebDataFlag:
			payload = append(payload, body...)
		case grpcWebTrailerFlag:
			status, msg := parseGRPCTrailer(body)
			if status != 0 {
				grpcStatus = status
			}
			if msg != "" {
				grpcMessage = msg
			}
		default:
			return nil, 0, "", fmt.Errorf("unsupported grpc-web frame flag %d", flag)
		}
	}
}

func parseGRPCTrailer(body []byte) (int, string) {
	status := 0
	msg := ""
	for _, line := range strings.Split(string(body), "\r\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			k, v, ok = strings.Cut(line, ": ")
		}
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "grpc-status":
			status, _ = strconv.Atoi(strings.TrimSpace(v))
		case "grpc-message":
			msg = strings.TrimSpace(v)
		}
	}
	return status, msg
}

func grpcStatusHTTP(code int) int {
	switch code {
	case 0:
		return http.StatusOK
	case 3, 11:
		return http.StatusBadRequest
	case 16:
		return http.StatusUnauthorized
	case 7:
		return http.StatusForbidden
	case 5:
		return http.StatusNotFound
	case 6:
		return http.StatusConflict
	case 8:
		return http.StatusTooManyRequests
	case 12:
		return http.StatusNotImplemented
	case 14:
		return http.StatusServiceUnavailable
	default:
		return http.StatusBadGateway
	}
}

func readAll(r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}
