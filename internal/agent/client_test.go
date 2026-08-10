package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestClientSendsResponsesRequestAndIdentityHeaders(t *testing.T) {
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("OpenAI-Organization"); got != "org_test" {
			t.Errorf("OpenAI-Organization = %q", got)
		}
		if got := r.Header.Get("OpenAI-Project"); got != "proj_test" {
			t.Errorf("OpenAI-Project = %q", got)
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request["model"] != "test-model" {
			t.Errorf("model = %#v", request["model"])
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(`{"id":"resp_test","status":"completed","output":[]}`)),
			Request:    r,
		}, nil
	})

	client, err := NewClient(ClientConfig{
		APIKey:       "secret",
		BaseURL:      "https://example.test/v1/",
		Organization: "org_test",
		Project:      "proj_test",
		Timeout:      time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	client.httpClient.Transport = transport
	response, err := client.CreateResponse(context.Background(), responseRequest{
		Model: "test-model",
		Input: "hello",
	})
	if err != nil {
		t.Fatalf("CreateResponse() error = %v", err)
	}
	if response.ID != "resp_test" {
		t.Fatalf("response id = %q", response.ID)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestNewClientRejectsInvalidConfiguration(t *testing.T) {
	if _, err := NewClient(ClientConfig{BaseURL: "https://api.openai.com/v1"}); err == nil {
		t.Fatal("empty API key accepted")
	}
	if _, err := NewClient(ClientConfig{APIKey: "secret", BaseURL: "not-a-url"}); err == nil {
		t.Fatal("invalid base URL accepted")
	}
}
