package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	client *http.Client
}

type ChatRequest struct {
	ProviderType string
	BaseURL      string
	APIKey       string
	Model        string
	SystemPrompt string
	UserPrompt   string
	MaxTokens    int
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens,omitempty"`
	Stream    bool          `json:"stream"`
}

type chatCompletionResponse struct {
	Choices []struct {
		Message struct {
			Content any `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func NewClient() *Client {
	return NewClientWithHTTPClient(&http.Client{Timeout: 30 * time.Second})
}

func NewClientWithHTTPClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{client: httpClient}
}

func (c *Client) GenerateReply(ctx context.Context, req ChatRequest) (string, error) {
	if !supportsOpenAICompatible(req.ProviderType) {
		return "", fmt.Errorf("provider type %s 暂未接入自动回复", strings.TrimSpace(req.ProviderType))
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		return "", errors.New("provider baseURL 不能为空")
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if apiKey == "" {
		return "", errors.New("provider api key 未解锁")
	}
	modelName := strings.TrimSpace(req.Model)
	if modelName == "" {
		return "", errors.New("model 不能为空")
	}
	userPrompt := strings.TrimSpace(req.UserPrompt)
	if userPrompt == "" {
		return "", errors.New("user prompt 不能为空")
	}

	payload := chatCompletionRequest{
		Model:    modelName,
		Messages: buildMessages(strings.TrimSpace(req.SystemPrompt), userPrompt),
		Stream:   false,
	}
	if req.MaxTokens > 0 {
		payload.MaxTokens = req.MaxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("序列化 chat completions 请求失败: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, completionEndpoint(baseURL), bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("创建 chat completions 请求失败: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+apiKey)

	response, err := c.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("调用模型接口失败: %w", err)
	}
	defer response.Body.Close()

	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return "", fmt.Errorf("读取模型响应失败: %w", err)
	}

	if response.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("模型接口返回异常(%d): %s", response.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	var result chatCompletionResponse
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return "", fmt.Errorf("解析模型响应失败: %w", err)
	}
	if result.Error != nil && strings.TrimSpace(result.Error.Message) != "" {
		return "", errors.New(strings.TrimSpace(result.Error.Message))
	}
	if len(result.Choices) == 0 {
		return "", errors.New("模型响应缺少 choices")
	}
	content := extractMessageContent(result.Choices[0].Message.Content)
	if content == "" {
		return "", errors.New("模型响应内容为空")
	}
	return content, nil
}

func supportsOpenAICompatible(providerType string) bool {
	switch strings.ToLower(strings.TrimSpace(providerType)) {
	case "", "openai", "deepseek", "custom", "azure-openai":
		return true
	default:
		return false
	}
}

func buildMessages(systemPrompt, userPrompt string) []chatMessage {
	messages := make([]chatMessage, 0, 2)
	if systemPrompt != "" {
		messages = append(messages, chatMessage{Role: "system", Content: systemPrompt})
	}
	messages = append(messages, chatMessage{Role: "user", Content: userPrompt})
	return messages
}

func completionEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

func extractMessageContent(content any) string {
	switch value := content.(type) {
	case string:
		return strings.TrimSpace(value)
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			switch piece := item.(type) {
			case string:
				piece = strings.TrimSpace(piece)
				if piece != "" {
					parts = append(parts, piece)
				}
			case map[string]any:
				text, _ := piece["text"].(string)
				text = strings.TrimSpace(text)
				if text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	default:
		return ""
	}
}
