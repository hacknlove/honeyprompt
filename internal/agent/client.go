package agent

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
	"time"
)

type ClientConfig struct {
	APIKey       string
	BaseURL      string
	Organization string
	Project      string
	Timeout      time.Duration
}

type Client struct {
	apiKey       string
	responsesURL string
	organization string
	project      string
	httpClient   *http.Client
}

func NewClient(config ClientConfig) (*Client, error) {
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, errors.New("API key is empty")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
	if baseURL == "" {
		return nil, errors.New("base URL is empty")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid base URL %q", config.BaseURL)
	}
	if config.Timeout <= 0 {
		config.Timeout = 2 * time.Minute
	}

	return &Client{
		apiKey:       config.APIKey,
		responsesURL: baseURL + "/responses",
		organization: config.Organization,
		project:      config.Project,
		httpClient:   &http.Client{Timeout: config.Timeout},
	}, nil
}

type responseRequest struct {
	Model              string           `json:"model"`
	Instructions       string           `json:"instructions,omitempty"`
	Input              any              `json:"input"`
	Tools              []Tool           `json:"tools,omitempty"`
	ToolChoice         string           `json:"tool_choice,omitempty"`
	PreviousResponseID string           `json:"previous_response_id,omitempty"`
	MaxOutputTokens    int              `json:"max_output_tokens,omitempty"`
	Reasoning          *reasoningConfig `json:"reasoning,omitempty"`
}

type reasoningConfig struct {
	Effort string `json:"effort"`
}

type functionCallOutput struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

type responseEnvelope struct {
	ID                string       `json:"id"`
	Status            string       `json:"status"`
	Output            []outputItem `json:"output"`
	Error             *apiError    `json:"error"`
	IncompleteDetails any          `json:"incomplete_details"`
}

type outputItem struct {
	Type      string        `json:"type"`
	CallID    string        `json:"call_id"`
	Name      string        `json:"name"`
	Arguments string        `json:"arguments"`
	Content   []contentItem `json:"content"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

type httpAPIError struct {
	StatusCode int
	Body       string
}

func (e *httpAPIError) Error() string {
	return fmt.Sprintf("Responses API returned HTTP %d: %s", e.StatusCode, e.Body)
}

func (c *Client) CreateResponse(ctx context.Context, request responseRequest) (responseEnvelope, error) {
	var response responseEnvelope

	body, err := json.Marshal(request)
	if err != nil {
		return response, fmt.Errorf("encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.responsesURL, bytes.NewReader(body))
	if err != nil {
		return response, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	if c.organization != "" {
		req.Header.Set("OpenAI-Organization", c.organization)
	}
	if c.project != "" {
		req.Header.Set("OpenAI-Project", c.project)
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		return response, fmt.Errorf("call Responses API: %w", err)
	}
	defer res.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return response, fmt.Errorf("read Responses API result: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		message := strings.TrimSpace(string(responseBody))
		if len(message) > 2000 {
			message = message[:2000] + "…"
		}
		return response, &httpAPIError{StatusCode: res.StatusCode, Body: message}
	}
	if err := json.Unmarshal(responseBody, &response); err != nil {
		return response, fmt.Errorf("decode Responses API result: %w", err)
	}
	if response.Error != nil {
		return response, fmt.Errorf("Responses API error %s: %s", response.Error.Code, response.Error.Message)
	}
	if response.ID == "" {
		return response, errors.New("Responses API result has no response id")
	}
	return response, nil
}
