package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// OpenAIVideoProvider forwards the standard OpenAI-compatible Videos API.
// Authentication, account scheduling, balance checks, and usage recording stay
// in the gateway handler. This adapter only owns the upstream HTTP contract.
type OpenAIVideoProvider struct {
	Client *http.Client
}

func NewOpenAIVideoProvider(client *http.Client) *OpenAIVideoProvider {
	if client == nil {
		client = http.DefaultClient
	}
	return &OpenAIVideoProvider{Client: client}
}

func (p *OpenAIVideoProvider) Create(ctx context.Context, account *Account, request GenericVideoRequest) (*GenericVideoResponse, error) {
	return p.do(ctx, account, http.MethodPost, "/v1/videos", request.RequestID, request.Body, request.ContentType)
}

func (p *OpenAIVideoProvider) Status(ctx context.Context, account *Account, request GenericVideoRequest) (*GenericVideoResponse, error) {
	if strings.TrimSpace(request.RequestID) == "" {
		return nil, errors.New("video request id is required")
	}
	return p.do(ctx, account, http.MethodGet, "/v1/videos/"+url.PathEscape(request.RequestID), request.RequestID, nil, "")
}

func (p *OpenAIVideoProvider) Content(ctx context.Context, account *Account, request GenericVideoRequest) (*GenericVideoResponse, error) {
	if strings.TrimSpace(request.RequestID) == "" {
		return nil, errors.New("video request id is required")
	}
	return p.do(ctx, account, http.MethodGet, "/v1/videos/"+url.PathEscape(request.RequestID)+"/content", request.RequestID, nil, "")
}

func (p *OpenAIVideoProvider) do(ctx context.Context, account *Account, method, endpoint, requestID string, body []byte, contentType string) (*GenericVideoResponse, error) {
	if account == nil {
		return nil, errors.New("video account is required")
	}
	baseURL := strings.TrimSpace(account.GetOpenAIFormatBaseURL())
	if baseURL == "" {
		return nil, errors.New("video account base url is empty")
	}
	requestURL := buildOpenAIEndpointURL(baseURL, endpoint)
	parsed, err := url.Parse(requestURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid video account base url")
	}

	req, err := http.NewRequestWithContext(ctx, method, requestURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if key := strings.TrimSpace(account.GetOpenAIProtocolAPIKey()); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if contentType != "" && body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")

	client := p.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	response := &GenericVideoResponse{
		StatusCode:      resp.StatusCode,
		ResponseBody:    responseBody,
		ResponseHeaders: resp.Header.Clone(),
	}
	if requestID != "" && endpoint == "/v1/videos/"+url.PathEscape(strings.TrimSpace(requestID)) {
		response.State = normalizeOpenAIVideoResponseState(responseBody)
	}
	if requestID != "" && endpoint == "/v1/videos/"+url.PathEscape(strings.TrimSpace(requestID))+"/content" {
		response.State = GenericVideoStateCompleted
		response.Result = &OpenAIForwardResult{
			RequestID:        strings.TrimSpace(requestID),
			ResponseID:       strings.TrimSpace(resp.Header.Get("X-Request-Id")),
			UpstreamEndpoint: endpoint,
			VideoCount:       1,
		}
	} else if parsedResponse := parseOpenAIVideoResponse(responseBody); parsedResponse != nil {
		response.Result = parsedResponse
		if response.State == GenericVideoStateUnknown {
			response.State = normalizeOpenAIVideoResponseState(responseBody)
		}
	}
	if response.State == "" {
		response.State = GenericVideoStateUnknown
	}
	return NormalizeGenericVideoResponse(response)
}

type openAIVideoResponse struct {
	ID         string `json:"id"`
	Object     string `json:"object"`
	Status     string `json:"status"`
	Model      string `json:"model"`
	Duration   int    `json:"duration"`
	Seconds    int    `json:"seconds"`
	Resolution string `json:"resolution"`
	Video      struct {
		URL    string `json:"url"`
		Status string `json:"status"`
	} `json:"video"`
	Content struct {
		URL string `json:"url"`
	} `json:"content"`
}

func parseOpenAIVideoResponse(body []byte) *OpenAIForwardResult {
	var payload openAIVideoResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil
	}
	if strings.TrimSpace(payload.ID) == "" && strings.TrimSpace(payload.Model) == "" && strings.TrimSpace(payload.Status) == "" {
		return nil
	}
	duration := payload.Duration
	if duration <= 0 {
		duration = payload.Seconds
	}
	return &OpenAIForwardResult{
		RequestID:             strings.TrimSpace(payload.ID),
		ResponseID:            strings.TrimSpace(payload.ID),
		Model:                 strings.TrimSpace(payload.Model),
		UpstreamModel:         strings.TrimSpace(payload.Model),
		UpstreamResponseModel: strings.TrimSpace(payload.Model),
		UpstreamEndpoint:      "/v1/videos",
		VideoCount:            1,
		VideoResolution:       strings.TrimSpace(payload.Resolution),
		VideoDurationSeconds:  duration,
	}
}

func normalizeOpenAIVideoResponseState(body []byte) GenericVideoState {
	var payload openAIVideoResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return GenericVideoStateUnknown
	}
	state := strings.TrimSpace(payload.Status)
	if state == "" {
		state = strings.TrimSpace(payload.Video.Status)
	}
	if state == "" && (strings.TrimSpace(payload.Video.URL) != "" || strings.TrimSpace(payload.Content.URL) != "") {
		return GenericVideoStateCompleted
	}
	return NormalizeGenericVideoState(state)
}

func (p *OpenAIVideoProvider) String() string {
	return "openai-videos"
}
