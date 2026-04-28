package qqofficial

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"myclaw/internal/model"
)

func TestHandleCallbackValidation(t *testing.T) {
	runtime := NewRuntime(model.QQOfficialConfig{
		Enabled:         true,
		AppID:           "1024",
		AppSecretSecret: "qqofficial.appSecret",
		BotSecretSecret: "qqofficial.botSecret",
		CallbackPath:    model.DefaultQQOfficialCallbackPath,
		OpenAPIBaseURL:  model.DefaultQQOfficialSandboxOpenAPIBaseURL,
		Sandbox:         true,
	})
	runtime.Unlock("app-secret-demo", "bot-secret-demo")

	body := []byte(`{"op":13,"d":{"plain_token":"Arq0D5A61EgUu4OxUvOp","event_ts":"1725442341"}}`)
	statusCode, payload, err := runtime.HandleCallback(http.Header{"X-Bot-Appid": []string{"1024"}}, body)
	if err != nil {
		t.Fatalf("handle validation callback: %v", err)
	}
	if statusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", statusCode)
	}
	ack, ok := payload.(map[string]string)
	if !ok {
		t.Fatalf("unexpected payload type: %#v", payload)
	}
	if ack["plain_token"] != "Arq0D5A61EgUu4OxUvOp" {
		t.Fatalf("unexpected plain token: %#v", ack)
	}
	if ack["signature"] == "" {
		t.Fatalf("expected signature in validation ack")
	}
}

func TestHandleDispatchCallbackExtractsC2CMessage(t *testing.T) {
	runtime := NewRuntime(model.QQOfficialConfig{
		Enabled:         true,
		AppID:           "1024",
		AppSecretSecret: "qqofficial.appSecret",
		BotSecretSecret: "qqofficial.botSecret",
		CallbackPath:    model.DefaultQQOfficialCallbackPath,
		OpenAPIBaseURL:  model.DefaultQQOfficialSandboxOpenAPIBaseURL,
		Sandbox:         true,
	})
	botSecret := "bot-secret-demo"
	runtime.Unlock("app-secret-demo", botSecret)

	body := []byte(`{"id":"evt-1","op":0,"d":{"id":"msg-1","content":"hello","author":{"user_openid":"user-1"},"timestamp":"2026-04-26T14:00:00+08:00"},"s":42,"t":"C2C_MESSAGE_CREATE"}`)
	timestamp := "1725442341"
	signature := mustSign(botSecret, timestamp, body)
	headers := http.Header{
		"X-Bot-Appid":           []string{"1024"},
		"X-Signature-Ed25519":   []string{signature},
		"X-Signature-Timestamp": []string{timestamp},
	}

	result, err := runtime.HandleCallbackEvent(headers, body)
	if err != nil {
		t.Fatalf("handle dispatch callback: %v", err)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", result.StatusCode)
	}
	ack, ok := result.Payload.(map[string]any)
	if !ok {
		t.Fatalf("unexpected payload type: %#v", result.Payload)
	}
	if ack["op"] != opHTTPCallbackACK || ack["d"] != 0 {
		t.Fatalf("unexpected ack: %#v", ack)
	}
	if result.Message == nil {
		t.Fatal("expected message event")
	}
	if result.Message.ChatType != ChatTypeC2C || result.Message.OpenID != "user-1" || result.Message.MessageID != "msg-1" {
		t.Fatalf("unexpected message event: %+v", result.Message)
	}
	status := runtime.Status()
	if status.LastEventID != "evt-1" || status.LastEventType != "C2C_MESSAGE_CREATE" {
		t.Fatalf("unexpected runtime status: %+v", status)
	}
}

func TestHandleDispatchCallbackExtractsChannelMessage(t *testing.T) {
	runtime := NewRuntime(model.QQOfficialConfig{
		Enabled:         true,
		AppID:           "1024",
		AppSecretSecret: "qqofficial.appSecret",
		BotSecretSecret: "qqofficial.botSecret",
		CallbackPath:    model.DefaultQQOfficialCallbackPath,
		OpenAPIBaseURL:  model.DefaultQQOfficialSandboxOpenAPIBaseURL,
		Sandbox:         true,
	})
	botSecret := "bot-secret-demo"
	runtime.Unlock("app-secret-demo", botSecret)

	body := []byte(`{"id":"evt-2","op":0,"d":{"id":"msg-2","content":"<@!123> hi","channel_id":"channel-1","guild_id":"guild-1","author":{"id":"user-2","username":"tester"}},"s":43,"t":"AT_MESSAGE_CREATE"}`)
	timestamp := "1725442441"
	signature := mustSign(botSecret, timestamp, body)
	headers := http.Header{
		"X-Bot-Appid":           []string{"1024"},
		"X-Signature-Ed25519":   []string{signature},
		"X-Signature-Timestamp": []string{timestamp},
	}

	result, err := runtime.HandleCallbackEvent(headers, body)
	if err != nil {
		t.Fatalf("handle channel dispatch callback: %v", err)
	}
	if result.Message == nil {
		t.Fatal("expected channel message event")
	}
	if result.Message.ChatType != ChatTypeChannel || result.Message.ChannelID != "channel-1" {
		t.Fatalf("unexpected channel message event: %+v", result.Message)
	}
}

func TestSendC2CText(t *testing.T) {
	var authHeader string
	var requestPath string
	var requestBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"token-demo","expires_in":7200}`))
		case "/v2/users/user-1/messages":
			authHeader = r.Header.Get("Authorization")
			requestPath = r.URL.Path
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("read message body: %v", err)
			}
			if err := json.Unmarshal(body, &requestBody); err != nil {
				t.Fatalf("decode message body: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"message-ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runtime := NewRuntime(model.QQOfficialConfig{
		Enabled:         true,
		AppID:           "1024",
		AppSecretSecret: "qqofficial.appSecret",
		BotSecretSecret: "qqofficial.botSecret",
		CallbackPath:    model.DefaultQQOfficialCallbackPath,
		OpenAPIBaseURL:  server.URL,
	})
	runtime.client = server.Client()
	runtime.tokenURL = server.URL + "/token"
	runtime.Unlock("app-secret-demo", "bot-secret-demo")

	result, err := runtime.SendC2CText(context.Background(), "user-1", "hello", "msg-1", "", 1)
	if err != nil {
		t.Fatalf("send c2c message: %v", err)
	}
	if authHeader != "QQBot token-demo" {
		t.Fatalf("unexpected authorization header: %s", authHeader)
	}
	if requestPath != "/v2/users/user-1/messages" {
		t.Fatalf("unexpected request path: %s", requestPath)
	}
	if requestBody["content"] != "hello" {
		t.Fatalf("unexpected request body: %#v", requestBody)
	}
	if requestBody["msg_id"] != "msg-1" {
		t.Fatalf("unexpected msg_id: %#v", requestBody)
	}
	if requestBody["msg_seq"] != float64(1) {
		t.Fatalf("unexpected msg_seq: %#v", requestBody)
	}
	if result["id"] != "message-ok" {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestSendChannelText(t *testing.T) {
	var requestPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"token-demo","expires_in":7200}`))
		case "/channels/channel-1/messages":
			requestPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"channel-message-ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runtime := NewRuntime(model.QQOfficialConfig{
		Enabled:         true,
		AppID:           "1024",
		AppSecretSecret: "qqofficial.appSecret",
		BotSecretSecret: "qqofficial.botSecret",
		CallbackPath:    model.DefaultQQOfficialCallbackPath,
		OpenAPIBaseURL:  server.URL,
	})
	runtime.client = server.Client()
	runtime.tokenURL = server.URL + "/token"
	runtime.Unlock("app-secret-demo", "bot-secret-demo")

	result, err := runtime.SendChannelText(context.Background(), "channel-1", "hello channel", "msg-2", "evt-2", 1)
	if err != nil {
		t.Fatalf("send channel message: %v", err)
	}
	if requestPath != "/channels/channel-1/messages" {
		t.Fatalf("unexpected request path: %s", requestPath)
	}
	if result["id"] != "channel-message-ok" {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestGatewayBotURLUsesAccessToken(t *testing.T) {
	var authHeader string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"token-demo","expires_in":7200}`))
		case "/gateway/bot":
			authHeader = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"url":"wss://example.com/websocket"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	runtime := NewRuntime(model.QQOfficialConfig{
		Enabled:         true,
		AppID:           "1024",
		AppSecretSecret: "qqofficial.appSecret",
		BotSecretSecret: "qqofficial.botSecret",
		CallbackPath:    model.DefaultQQOfficialCallbackPath,
		OpenAPIBaseURL:  server.URL,
	})
	runtime.client = server.Client()
	runtime.tokenURL = server.URL + "/token"
	runtime.Unlock("app-secret-demo", "bot-secret-demo")

	gatewayURL, err := runtime.gatewayBotURL(context.Background())
	if err != nil {
		t.Fatalf("get gateway bot url: %v", err)
	}
	if gatewayURL != "wss://example.com/websocket" {
		t.Fatalf("unexpected gateway url: %s", gatewayURL)
	}
	if authHeader != "QQBot token-demo" {
		t.Fatalf("unexpected authorization header: %s", authHeader)
	}
}

func TestBuildGatewayIdentifyPayload(t *testing.T) {
	payload := buildGatewayIdentifyPayload("token-demo")
	if payload["op"] != float64(0) {
		// keep compile-time type assertions below
	}
	detail, ok := payload["d"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected identify payload: %#v", payload)
	}
	if detail["token"] != "QQBot token-demo" {
		t.Fatalf("unexpected identify token: %#v", detail)
	}
	if detail["intents"] != qqOfficialGatewayIntents {
		t.Fatalf("unexpected identify intents: %#v", detail)
	}
	shard, ok := detail["shard"].([]int)
	if !ok || len(shard) != 2 || shard[0] != 0 || shard[1] != 1 {
		t.Fatalf("unexpected identify shard: %#v", detail["shard"])
	}
}

func mustSign(secret, timestamp string, body []byte) string {
	_, privateKey, err := deriveKeyPair(secret)
	if err != nil {
		panic(err)
	}
	signature := ed25519.Sign(privateKey, append([]byte(timestamp), body...))
	return hex.EncodeToString(signature)
}
