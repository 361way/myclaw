package qqofficial

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"myclaw/internal/model"
)

const (
	opDispatch           = 0
	opHeartbeat          = 1
	opHeartbeatACK       = 11
	opHTTPCallbackACK    = 12
	opCallbackValidation = 13
)

var errUnsupportedDispatchEvent = errors.New("unsupported qq official dispatch event")

type ChatType string

const (
	ChatTypeC2C     ChatType = "c2c"
	ChatTypeGroup   ChatType = "group"
	ChatTypeChannel ChatType = "channel"
)

type CallbackResult struct {
	StatusCode int
	Payload    any
	Message    *MessageEvent
}

type MessageEvent struct {
	EventID        string   `json:"eventId"`
	EventType      string   `json:"eventType"`
	ChatType       ChatType `json:"chatType"`
	MessageID      string   `json:"messageId"`
	Content        string   `json:"content"`
	OpenID         string   `json:"openid,omitempty"`
	GroupOpenID    string   `json:"groupOpenid,omitempty"`
	ChannelID      string   `json:"channelId,omitempty"`
	GuildID        string   `json:"guildId,omitempty"`
	AuthorID       string   `json:"authorId,omitempty"`
	AuthorUsername string   `json:"authorUsername,omitempty"`
	AuthorBot      bool     `json:"authorBot,omitempty"`
	Timestamp      string   `json:"timestamp,omitempty"`
	Seq            int      `json:"seq,omitempty"`
}

type Runtime struct {
	mu                   sync.RWMutex
	cfg                  model.QQOfficialConfig
	appSecret            string
	botSecret            string
	accessToken          string
	accessTokenExpiresAt time.Time
	lastEventID          string
	lastEventType        string
	lastEventAt          time.Time
	lastError            string
	client               *http.Client
	tokenURL             string
	messageHandler       func(MessageEvent)
	gatewayCancel        context.CancelFunc
	gatewayRunning       bool
}

type eventEnvelope struct {
	ID string          `json:"id,omitempty"`
	Op int             `json:"op"`
	D  json.RawMessage `json:"d,omitempty"`
	S  uint32          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
}

type validationPayload struct {
	PlainToken string `json:"plain_token"`
	EventTS    string `json:"event_ts"`
}

type accessTokenResponse struct {
	AccessToken string          `json:"access_token"`
	ExpiresIn   json.RawMessage `json:"expires_in"`
}

type textMessageRequest struct {
	Content string `json:"content"`
	MsgType int    `json:"msg_type"`
	MsgID   string `json:"msg_id,omitempty"`
	EventID string `json:"event_id,omitempty"`
	MsgSeq  int    `json:"msg_seq,omitempty"`
}

type dispatchMessagePayload struct {
	ID          string        `json:"id"`
	Content     string        `json:"content"`
	Timestamp   string        `json:"timestamp,omitempty"`
	GroupOpenID string        `json:"group_openid,omitempty"`
	ChannelID   string        `json:"channel_id,omitempty"`
	GuildID     string        `json:"guild_id,omitempty"`
	Author      messageAuthor `json:"author,omitempty"`
	Seq         int           `json:"seq,omitempty"`
}

type messageAuthor struct {
	ID           string `json:"id,omitempty"`
	Username     string `json:"username,omitempty"`
	UserOpenID   string `json:"user_openid,omitempty"`
	MemberOpenID string `json:"member_openid,omitempty"`
	Bot          bool   `json:"bot,omitempty"`
}

func NewRuntime(cfg model.QQOfficialConfig) *Runtime {
	return &Runtime{
		cfg:      cfg,
		client:   &http.Client{Timeout: 10 * time.Second},
		tokenURL: model.QQOfficialAccessTokenURL,
	}
}

func (r *Runtime) Configure(cfg model.QQOfficialConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	secretsChanged := r.cfg.AppID != cfg.AppID || r.cfg.AppSecretSecret != cfg.AppSecretSecret || r.cfg.BotSecretSecret != cfg.BotSecretSecret
	r.cfg = cfg
	if secretsChanged {
		r.appSecret = ""
		r.botSecret = ""
		r.accessToken = ""
		r.accessTokenExpiresAt = time.Time{}
	}
}

func (r *Runtime) Unlock(appSecret, botSecret string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appSecret = strings.TrimSpace(appSecret)
	r.botSecret = strings.TrimSpace(botSecret)
	if r.botSecret == "" {
		r.botSecret = r.appSecret
	}
	r.accessToken = ""
	r.accessTokenExpiresAt = time.Time{}
	r.lastError = ""
}

func (r *Runtime) Status() model.QQOfficialStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	status := model.QQOfficialStatus{
		Enabled:         r.cfg.Enabled,
		Configured:      r.cfg.AppID != "" && r.cfg.AppSecretSecret != "" && r.cfg.BotSecretSecret != "",
		Unlocked:        r.appSecret != "" && r.botSecret != "",
		Sandbox:         r.cfg.Sandbox,
		AppID:           r.cfg.AppID,
		AppSecretSecret: r.cfg.AppSecretSecret,
		BotSecretSecret: r.cfg.BotSecretSecret,
		CallbackPath:    r.cfg.CallbackPath,
		OpenAPIBaseURL:  r.cfg.OpenAPIBaseURL,
		LastEventID:     r.lastEventID,
		LastEventType:   r.lastEventType,
		LastError:       r.lastError,
	}
	if !r.accessTokenExpiresAt.IsZero() {
		expiresAt := r.accessTokenExpiresAt
		status.AccessTokenExpiresAt = &expiresAt
	}
	if !r.lastEventAt.IsZero() {
		lastEventAt := r.lastEventAt
		status.LastEventAt = &lastEventAt
	}
	return status
}

func (r *Runtime) HandleCallback(headers http.Header, body []byte) (int, any, error) {
	result, err := r.HandleCallbackEvent(headers, body)
	return result.StatusCode, result.Payload, err
}

func (r *Runtime) HandleCallbackEvent(headers http.Header, body []byte) (CallbackResult, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		err := errors.New("QQ 官方 webhook 请求体不能为空")
		r.setLastError(err)
		return CallbackResult{StatusCode: http.StatusBadRequest}, err
	}
	body = append([]byte(nil), body...)
	envelope, err := parseEnvelope(body)
	if err != nil {
		r.setLastError(err)
		return CallbackResult{StatusCode: http.StatusBadRequest}, err
	}
	if err := r.ensureAppIDHeader(headers.Get("X-Bot-Appid")); err != nil {
		r.setLastError(err)
		return CallbackResult{StatusCode: http.StatusUnauthorized}, err
	}

	switch envelope.Op {
	case opCallbackValidation:
		ack, err := r.buildValidationACK(envelope)
		if err != nil {
			r.setLastError(err)
			return CallbackResult{StatusCode: http.StatusBadRequest}, err
		}
		r.clearLastError()
		return CallbackResult{StatusCode: http.StatusOK, Payload: ack}, nil
	case opHeartbeat:
		r.clearLastError()
		return CallbackResult{StatusCode: http.StatusOK, Payload: map[string]any{"op": opHeartbeatACK, "d": envelope.S}}, nil
	case opDispatch:
		if err := r.VerifySignature(headers, body); err != nil {
			r.setLastError(err)
			return CallbackResult{StatusCode: http.StatusUnauthorized}, err
		}
		r.rememberEvent(envelope.ID, envelope.T)
		ack := map[string]any{"op": opHTTPCallbackACK, "d": 0}
		message, err := parseDispatchMessageEvent(envelope)
		if err != nil {
			if errors.Is(err, errUnsupportedDispatchEvent) {
				r.clearLastError()
				return CallbackResult{StatusCode: http.StatusOK, Payload: ack}, nil
			}
			r.setLastError(err)
			return CallbackResult{StatusCode: http.StatusOK, Payload: ack}, nil
		}
		r.clearLastError()
		return CallbackResult{StatusCode: http.StatusOK, Payload: ack, Message: message}, nil
	default:
		err := fmt.Errorf("暂不支持的 QQ 官方 webhook op: %d", envelope.Op)
		r.setLastError(err)
		return CallbackResult{StatusCode: http.StatusBadRequest, Payload: map[string]any{"op": opHTTPCallbackACK, "d": 1}}, err
	}
}

func (r *Runtime) VerifySignature(headers http.Header, body []byte) error {
	botSecret, err := r.currentBotSecret()
	if err != nil {
		return err
	}
	signatureHex := strings.TrimSpace(headers.Get("X-Signature-Ed25519"))
	if signatureHex == "" {
		return errors.New("缺少 X-Signature-Ed25519")
	}
	timestamp := strings.TrimSpace(headers.Get("X-Signature-Timestamp"))
	if timestamp == "" {
		return errors.New("缺少 X-Signature-Timestamp")
	}
	signature, err := hex.DecodeString(signatureHex)
	if err != nil {
		return fmt.Errorf("解析 X-Signature-Ed25519 失败: %w", err)
	}
	if len(signature) != ed25519.SignatureSize || signature[63]&224 != 0 {
		return errors.New("QQ 官方 webhook 签名长度或格式无效")
	}
	publicKey, _, err := deriveKeyPair(botSecret)
	if err != nil {
		return err
	}
	payload := make([]byte, 0, len(timestamp)+len(body))
	payload = append(payload, timestamp...)
	payload = append(payload, body...)
	if !ed25519.Verify(publicKey, payload, signature) {
		return errors.New("QQ 官方 webhook 验签失败")
	}
	return nil
}

func (r *Runtime) SendC2CText(ctx context.Context, openid, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	openid = strings.TrimSpace(openid)
	if openid == "" {
		return nil, errors.New("openid 不能为空")
	}
	return r.sendTextMessage(ctx, "/v2/users/"+url.PathEscape(openid)+"/messages", content, msgID, eventID, msgSeq)
}

func (r *Runtime) SendGroupText(ctx context.Context, groupOpenID, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	groupOpenID = strings.TrimSpace(groupOpenID)
	if groupOpenID == "" {
		return nil, errors.New("groupOpenid 不能为空")
	}
	return r.sendTextMessage(ctx, "/v2/groups/"+url.PathEscape(groupOpenID)+"/messages", content, msgID, eventID, msgSeq)
}

func (r *Runtime) SendChannelText(ctx context.Context, channelID, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return nil, errors.New("channelId 不能为空")
	}
	return r.sendTextMessage(ctx, "/channels/"+url.PathEscape(channelID)+"/messages", content, msgID, eventID, msgSeq)
}

func (r *Runtime) sendTextMessage(ctx context.Context, path, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	content = strings.TrimSpace(content)
	msgID = strings.TrimSpace(msgID)
	eventID = strings.TrimSpace(eventID)
	if content == "" {
		return nil, errors.New("content 不能为空")
	}
	payload := textMessageRequest{
		Content: content,
		MsgType: 0,
		MsgID:   msgID,
		EventID: eventID,
	}
	if payload.MsgID != "" || payload.EventID != "" {
		if msgSeq <= 0 {
			msgSeq = 1
		}
		payload.MsgSeq = msgSeq
	}
	result, err := r.postJSON(ctx, path, payload)
	if err != nil {
		r.setLastError(err)
		return nil, err
	}
	r.clearLastError()
	return result, nil
}

func (r *Runtime) postJSON(ctx context.Context, path string, payload any) (map[string]any, error) {
	accessToken, err := r.accessTokenForRequest(ctx)
	if err != nil {
		return nil, err
	}
	cfg := r.currentConfig()
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化 QQ 官方请求失败: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.OpenAPIBaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("创建 QQ 官方请求失败: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "QQBot "+accessToken)
	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("调用 QQ 官方 OpenAPI 失败: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("读取 QQ 官方响应失败: %w", err)
	}
	if response.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("QQ 官方 OpenAPI 返回异常(%d): %s", response.StatusCode, strings.TrimSpace(string(responseBody)))
	}
	if len(bytes.TrimSpace(responseBody)) == 0 {
		return map[string]any{"status": "ok"}, nil
	}
	var result map[string]any
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return map[string]any{"raw": string(responseBody)}, nil
	}
	return result, nil
}

func (r *Runtime) accessTokenForRequest(ctx context.Context) (string, error) {
	r.mu.RLock()
	cfg := r.cfg
	cachedToken := r.accessToken
	expiresAt := r.accessTokenExpiresAt
	appSecret := r.appSecret
	client := r.client
	tokenURL := r.tokenURL
	r.mu.RUnlock()

	if !cfg.Enabled {
		return "", errors.New("QQ 官方机器人未启用")
	}
	if strings.TrimSpace(appSecret) == "" {
		return "", errors.New("QQ 官方机器人尚未解锁 app secret")
	}
	if cachedToken != "" && time.Until(expiresAt) > 60*time.Second {
		return cachedToken, nil
	}

	requestBody, err := json.Marshal(map[string]string{
		"appId":        cfg.AppID,
		"clientSecret": appSecret,
	})
	if err != nil {
		return "", fmt.Errorf("序列化 access token 请求失败: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, bytes.NewReader(requestBody))
	if err != nil {
		return "", fmt.Errorf("创建 access token 请求失败: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("获取 QQ access token 失败: %w", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		return "", fmt.Errorf("读取 access token 响应失败: %w", err)
	}
	if response.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("获取 QQ access token 失败(%d): %s", response.StatusCode, strings.TrimSpace(string(responseBody)))
	}
	var tokenResp accessTokenResponse
	if err := json.Unmarshal(responseBody, &tokenResp); err != nil {
		return "", fmt.Errorf("解析 access token 响应失败: %w", err)
	}
	if tokenResp.AccessToken == "" {
		return "", errors.New("QQ access token 响应缺少 access_token")
	}
	expiresIn, err := parseExpiresIn(tokenResp.ExpiresIn)
	if err != nil {
		return "", err
	}
	if expiresIn <= 0 {
		expiresIn = 7200
	}

	expiresTime := time.Now().Add(time.Duration(expiresIn) * time.Second)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.accessToken = tokenResp.AccessToken
	r.accessTokenExpiresAt = expiresTime
	return r.accessToken, nil
}

func (r *Runtime) buildValidationACK(envelope eventEnvelope) (map[string]string, error) {
	botSecret, err := r.currentBotSecret()
	if err != nil {
		return nil, err
	}
	var payload validationPayload
	if err := json.Unmarshal(envelope.D, &payload); err != nil {
		return nil, fmt.Errorf("解析 QQ 回调验证请求失败: %w", err)
	}
	if payload.PlainToken == "" || payload.EventTS == "" {
		return nil, errors.New("QQ 回调验证请求缺少 plain_token 或 event_ts")
	}
	_, privateKey, err := deriveKeyPair(botSecret)
	if err != nil {
		return nil, err
	}
	signature := ed25519.Sign(privateKey, []byte(payload.EventTS+payload.PlainToken))
	return map[string]string{
		"plain_token": payload.PlainToken,
		"signature":   hex.EncodeToString(signature),
	}, nil
}

func parseEnvelope(body []byte) (eventEnvelope, error) {
	var envelope eventEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return eventEnvelope{}, fmt.Errorf("解析 QQ 官方 webhook 请求失败: %w", err)
	}
	return envelope, nil
}

func parseDispatchMessageEvent(envelope eventEnvelope) (*MessageEvent, error) {
	switch envelope.T {
	case "C2C_MESSAGE_CREATE", "GROUP_AT_MESSAGE_CREATE", "AT_MESSAGE_CREATE":
	default:
		return nil, errUnsupportedDispatchEvent
	}

	var payload dispatchMessagePayload
	if err := json.Unmarshal(envelope.D, &payload); err != nil {
		return nil, fmt.Errorf("解析 QQ 官方消息事件失败: %w", err)
	}
	payload.ID = strings.TrimSpace(payload.ID)
	payload.Content = strings.TrimSpace(payload.Content)
	payload.GroupOpenID = strings.TrimSpace(payload.GroupOpenID)
	payload.ChannelID = strings.TrimSpace(payload.ChannelID)
	payload.GuildID = strings.TrimSpace(payload.GuildID)
	payload.Author.ID = strings.TrimSpace(payload.Author.ID)
	payload.Author.Username = strings.TrimSpace(payload.Author.Username)
	payload.Author.UserOpenID = strings.TrimSpace(payload.Author.UserOpenID)
	payload.Author.MemberOpenID = strings.TrimSpace(payload.Author.MemberOpenID)

	event := &MessageEvent{
		EventID:        strings.TrimSpace(envelope.ID),
		EventType:      strings.TrimSpace(envelope.T),
		MessageID:      payload.ID,
		Content:        payload.Content,
		ChannelID:      payload.ChannelID,
		GuildID:        payload.GuildID,
		GroupOpenID:    payload.GroupOpenID,
		AuthorID:       firstNonEmpty(payload.Author.UserOpenID, payload.Author.MemberOpenID, payload.Author.ID),
		AuthorUsername: payload.Author.Username,
		AuthorBot:      payload.Author.Bot,
		Timestamp:      strings.TrimSpace(payload.Timestamp),
		Seq:            payload.Seq,
	}

	switch envelope.T {
	case "C2C_MESSAGE_CREATE":
		event.ChatType = ChatTypeC2C
		event.OpenID = firstNonEmpty(payload.Author.UserOpenID, payload.Author.ID)
		if event.OpenID == "" || event.MessageID == "" {
			return nil, errors.New("C2C_MESSAGE_CREATE 缺少 openid 或 message id")
		}
	case "GROUP_AT_MESSAGE_CREATE":
		event.ChatType = ChatTypeGroup
		if event.GroupOpenID == "" || event.MessageID == "" {
			return nil, errors.New("GROUP_AT_MESSAGE_CREATE 缺少 group_openid 或 message id")
		}
	case "AT_MESSAGE_CREATE":
		event.ChatType = ChatTypeChannel
		if event.ChannelID == "" || event.MessageID == "" {
			return nil, errors.New("AT_MESSAGE_CREATE 缺少 channel_id 或 message id")
		}
	}

	return event, nil
}

func deriveKeyPair(secret string) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil, nil, errors.New("QQ 官方机器人 bot secret 未解锁")
	}
	seed := secret
	for len(seed) < ed25519.SeedSize {
		seed += seed
	}
	privateKey := ed25519.NewKeyFromSeed([]byte(seed[:ed25519.SeedSize]))
	publicKey, ok := privateKey.Public().(ed25519.PublicKey)
	if !ok {
		return nil, nil, errors.New("生成 QQ 官方验签公钥失败")
	}
	return publicKey, privateKey, nil
}

func parseExpiresIn(raw json.RawMessage) (int, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return 7200, nil
	}
	var number int
	if err := json.Unmarshal(raw, &number); err == nil {
		return number, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		parsed, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			return 0, fmt.Errorf("解析 expires_in 失败: %w", err)
		}
		return parsed, nil
	}
	return 0, errors.New("QQ access token 响应中的 expires_in 格式无效")
}

func (r *Runtime) currentConfig() model.QQOfficialConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

func (r *Runtime) currentBotSecret() (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if strings.TrimSpace(r.botSecret) == "" {
		return "", errors.New("QQ 官方机器人尚未解锁 bot secret")
	}
	return r.botSecret, nil
}

func (r *Runtime) ensureAppIDHeader(appID string) error {
	cfg := r.currentConfig()
	appID = strings.TrimSpace(appID)
	if appID == "" || cfg.AppID == "" {
		return nil
	}
	if appID != cfg.AppID {
		return fmt.Errorf("X-Bot-Appid 与当前配置不匹配: %s", appID)
	}
	return nil
}

func (r *Runtime) rememberEvent(eventID, eventType string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastEventID = strings.TrimSpace(eventID)
	r.lastEventType = strings.TrimSpace(eventType)
	r.lastEventAt = time.Now().UTC()
}

// RecordAutoReplyError lets the service layer surface auto-reply failures in Status().
func (r *Runtime) RecordAutoReplyError(err error) {
	r.setLastError(err)
}

func (r *Runtime) setLastError(err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastError = err.Error()
}

func (r *Runtime) clearLastError() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastError = ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			return value
		}
	}
	return ""
}
