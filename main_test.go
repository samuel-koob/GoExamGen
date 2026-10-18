package main

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatAPIPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "default", want: "/v1/chat/completions"},
		{name: "Open WebUI", path: "/api/chat/completions", want: "/api/chat/completions"},
		{name: "missing leading slash", path: "api/chat/completions", want: "/api/chat/completions"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := chatAPIPath(test.path); got != test.want {
				t.Errorf("chatAPIPath(%q) = %q, want %q", test.path, got, test.want)
			}
		})
	}
}

func TestLLMErrorLoggingTransportLogsAndPreservesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"detail":"model unavailable"}`, http.StatusBadRequest)
	}))
	defer server.Close()

	originalOutput := log.Writer()
	var logOutput strings.Builder
	log.SetOutput(&logOutput)
	t.Cleanup(func() { log.SetOutput(originalOutput) })

	client := &http.Client{Transport: llmErrorLoggingTransport{base: http.DefaultTransport}}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("GET error = %v", err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	if !strings.Contains(string(body), "model unavailable") {
		t.Fatalf("response body = %q, want original error body", body)
	}
	if !strings.Contains(logOutput.String(), "HTTP 400") || !strings.Contains(logOutput.String(), "model unavailable") {
		t.Fatalf("log output = %q, want status and error detail", logOutput.String())
	}
}
