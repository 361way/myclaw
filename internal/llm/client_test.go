package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGenerateReply(t *testing.T) {
	var authHeader string
	var requestPath string
	var requestBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		requestPath = r.URL.Path
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		if err := json.Unmarshal(body, &requestBody); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hello back"}}]}`))
	}))
	defer server.Close()

	client := NewClientWithHTTPClient(server.Client())
	reply, err := client.GenerateReply(context.Background(), ChatRequest{
		ProviderType: "openai",
		BaseURL:      server.URL + "/v1",
		APIKey:       "sk-demo",
		Model:        "deepseek-v4-flash",
		SystemPrompt: "你是测试助手",
		UserPrompt:   "你好",
		MaxTokens:    128,
	})
	if err != nil {
		t.Fatalf("generate reply: %v", err)
	}
	if reply != "hello back" {
		t.Fatalf("unexpected reply: %s", reply)
	}
	if authHeader != "Bearer sk-demo" {
		t.Fatalf("unexpected authorization header: %s", authHeader)
	}
	if requestPath != "/v1/chat/completions" {
		t.Fatalf("unexpected request path: %s", requestPath)
	}
	if requestBody["model"] != "deepseek-v4-flash" {
		t.Fatalf("unexpected request body: %#v", requestBody)
	}
}

func TestExtractMessageContentFromArray(t *testing.T) {
	content := extractMessageContent([]any{
		map[string]any{"text": "first"},
		map[string]any{"text": "second"},
	})
	if content != "first\nsecond" {
		t.Fatalf("unexpected content: %s", content)
	}
}
