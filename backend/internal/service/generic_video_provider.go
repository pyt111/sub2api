package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

// GenericVideoEndpoint identifies one operation in the provider-neutral video
// contract. A provider adapter owns the upstream URL and body translation.
// The HTTP handler remains responsible for authentication, account scheduling,
// billing, and writing the returned response to the client.
type GenericVideoEndpoint string

const (
	GenericVideoEndpointCreate  GenericVideoEndpoint = "create"
	GenericVideoEndpointStatus  GenericVideoEndpoint = "status"
	GenericVideoEndpointContent GenericVideoEndpoint = "content"
)

// GenericVideoRequest contains the request data passed from the gateway to a
// video provider. Body is kept as bytes so JSON and multipart requests can be
// forwarded without losing fields that a provider adapter does not know about.
type GenericVideoRequest struct {
	Endpoint    GenericVideoEndpoint
	RequestID   string
	Model       string
	Body        []byte
	ContentType string
	Headers     http.Header
}

// GenericVideoResponse is the provider-neutral result returned by an adapter.
// ResponseBody and ResponseHeaders are suitable for the downstream HTTP
// response. Result carries the normalized billing fields used by
// OpenAIGatewayService.RecordUsage.
type GenericVideoResponse struct {
	StatusCode      int
	ResponseBody    []byte
	ResponseHeaders http.Header
	Result          *OpenAIForwardResult
	State           GenericVideoState
}

// GenericVideoState is the normalized lifecycle state of an asynchronous
// provider task.
type GenericVideoState string

const (
	GenericVideoStateUnknown   GenericVideoState = "unknown"
	GenericVideoStatePending   GenericVideoState = "pending"
	GenericVideoStateCompleted GenericVideoState = "completed"
	GenericVideoStateFailed    GenericVideoState = "failed"
)

func (s GenericVideoState) Terminal() bool {
	return s == GenericVideoStateCompleted || s == GenericVideoStateFailed
}

// GenericVideoProvider is the adapter boundary for provider-specific video
// protocols. Implementations should return a task id from Create, normalize
// provider status values in Status, and return bytes suitable for streaming in
// Content. Billing is deliberately outside this interface so all providers use
// the existing Sub2API balance and usage pipeline.
type GenericVideoProvider interface {
	Create(context.Context, *Account, GenericVideoRequest) (*GenericVideoResponse, error)
	Status(context.Context, *Account, GenericVideoRequest) (*GenericVideoResponse, error)
	Content(context.Context, *Account, GenericVideoRequest) (*GenericVideoResponse, error)
}

// NormalizeGenericVideoState maps common asynchronous API status values to the
// states used by the gateway. Unknown values are kept explicit so a handler can
// fail closed instead of charging an unfinished task.
func NormalizeGenericVideoState(value string) GenericVideoState {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "queued", "pending", "processing", "running", "in_progress", "in-progress", "submitted", "created":
		return GenericVideoStatePending
	case "completed", "complete", "succeeded", "success", "done", "finished", "ready":
		return GenericVideoStateCompleted
	case "failed", "failure", "error", "cancelled", "canceled", "expired", "rejected":
		return GenericVideoStateFailed
	default:
		return GenericVideoStateUnknown
	}
}

// NormalizeGenericVideoResponse validates the minimum response contract before
// the handler writes a response or records usage. A successful response must
// include a normalized lifecycle state. Completed responses need a result with
// a stable task id when the provider returned one.
func NormalizeGenericVideoResponse(response *GenericVideoResponse) (*GenericVideoResponse, error) {
	if response == nil {
		return nil, errors.New("generic video provider returned an empty response")
	}
	if response.StatusCode == 0 {
		response.StatusCode = http.StatusOK
	}
	if response.StatusCode < 100 || response.StatusCode > 599 {
		return nil, errors.New("generic video provider returned an invalid status code")
	}
	if response.ResponseHeaders == nil {
		response.ResponseHeaders = make(http.Header)
	}
	if response.State == "" {
		response.State = GenericVideoStateUnknown
	}
	if response.State == GenericVideoStateCompleted {
		if response.Result == nil {
			return nil, errors.New("generic video provider completed without a billing result")
		}
		if response.Result.VideoCount <= 0 {
			response.Result.VideoCount = 1
		}
	}
	return response, nil
}
