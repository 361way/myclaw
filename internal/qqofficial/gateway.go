package qqofficial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	stdruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	opReconnect              = 7
	opInvalidSession         = 9
	opHello                  = 10
	qqOfficialGatewayIntents = (1 << 25) | (1 << 30)
)

type gatewayHelloPayload struct {
	HeartbeatInterval int `json:"heartbeat_interval"`
}

type gatewayReadyPayload struct {
	SessionID string `json:"session_id"`
}

type gatewayURLResponse struct {
	URL string `json:"url"`
}

func (r *Runtime) SetMessageHandler(handler func(MessageEvent)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messageHandler = handler
}

func (r *Runtime) StartGatewayLoop() {
	r.mu.Lock()
	if !r.cfg.Enabled || strings.TrimSpace(r.appSecret) == "" {
		r.mu.Unlock()
		return
	}
	if r.gatewayRunning {
		r.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.gatewayCancel = cancel
	r.gatewayRunning = true
	r.mu.Unlock()
	go r.gatewayLoop(ctx)
}

func (r *Runtime) StopGatewayLoop() {
	r.mu.Lock()
	cancel := r.gatewayCancel
	r.gatewayCancel = nil
	r.gatewayRunning = false
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Runtime) gatewayLoop(ctx context.Context) {
	for {
		err := r.runGatewaySession(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			r.setLastError(err)
			log.Printf("qq official gateway session ended: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (r *Runtime) runGatewaySession(ctx context.Context) error {
	gatewayURL, err := r.gatewayBotURL(ctx)
	if err != nil {
		return err
	}
	accessToken, err := r.accessTokenForRequest(ctx)
	if err != nil {
		return err
	}

	dialer := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 15 * time.Second,
	}
	conn, _, err := dialer.DialContext(ctx, gatewayURL, nil)
	if err != nil {
		return fmt.Errorf("连接 QQ Gateway 失败: %w", err)
	}
	defer conn.Close()

	heartbeatInterval, err := readGatewayHello(conn)
	if err != nil {
		return err
	}

	writeMu := &sync.Mutex{}
	if err := writeGatewayJSON(conn, writeMu, buildGatewayIdentifyPayload(accessToken)); err != nil {
		return fmt.Errorf("发送 QQ Gateway Identify 失败: %w", err)
	}

	var seqMu sync.RWMutex
	var lastSeq *uint32
	setSeq := func(value uint32) {
		seqMu.Lock()
		defer seqMu.Unlock()
		copied := value
		lastSeq = &copied
	}
	getSeq := func() any {
		seqMu.RLock()
		defer seqMu.RUnlock()
		if lastSeq == nil {
			return nil
		}
		return *lastSeq
	}

	heartbeatCtx, heartbeatCancel := context.WithCancel(ctx)
	defer heartbeatCancel()
	heartbeatErrCh := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-ticker.C:
				if err := writeGatewayJSON(conn, writeMu, map[string]any{"op": opHeartbeat, "d": getSeq()}); err != nil {
					select {
					case heartbeatErrCh <- fmt.Errorf("发送 QQ Gateway 心跳失败: %w", err):
					default:
					}
					return
				}
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-heartbeatErrCh:
			return err
		default:
		}

		_, raw, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("读取 QQ Gateway 消息失败: %w", err)
		}
		var envelope eventEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			r.setLastError(fmt.Errorf("解析 QQ Gateway payload 失败: %w", err))
			continue
		}
		if envelope.S != 0 {
			setSeq(envelope.S)
		}
		switch envelope.Op {
		case opDispatch:
			if strings.EqualFold(strings.TrimSpace(envelope.T), "READY") {
				var ready gatewayReadyPayload
				if err := json.Unmarshal(envelope.D, &ready); err == nil {
					log.Printf("qq official gateway ready, session=%s", strings.TrimSpace(ready.SessionID))
				}
				r.clearLastError()
				continue
			}
			message, err := parseDispatchMessageEvent(envelope)
			if err != nil {
				if errors.Is(err, errUnsupportedDispatchEvent) {
					continue
				}
				r.setLastError(err)
				continue
			}
			r.rememberEvent(envelope.ID, envelope.T)
			r.clearLastError()
			r.emitMessage(*message)
		case opHeartbeatACK:
			r.clearLastError()
		case opReconnect:
			return errors.New("QQ Gateway 要求重新连接")
		case opInvalidSession:
			return errors.New("QQ Gateway 会话已失效")
		case opHello:
			continue
		default:
			continue
		}
	}
}

func (r *Runtime) gatewayBotURL(ctx context.Context) (string, error) {
	accessToken, err := r.accessTokenForRequest(ctx)
	if err != nil {
		return "", err
	}
	cfg := r.currentConfig()
	endpoint := strings.TrimRight(cfg.OpenAPIBaseURL, "/") + "/gateway/bot"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("创建 QQ Gateway 地址请求失败: %w", err)
	}
	request.Header.Set("Authorization", "QQBot "+accessToken)
	response, err := r.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("获取 QQ Gateway 地址失败: %w", err)
	}
	defer response.Body.Close()
	var payload gatewayURLResponse
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("解析 QQ Gateway 地址失败: %w", err)
	}
	payload.URL = strings.TrimSpace(payload.URL)
	if response.StatusCode >= http.StatusBadRequest {
		return "", fmt.Errorf("获取 QQ Gateway 地址失败(%d): %s", response.StatusCode, payload.URL)
	}
	if payload.URL == "" {
		return "", errors.New("QQ Gateway 地址响应缺少 url")
	}
	return payload.URL, nil
}

func buildGatewayIdentifyPayload(accessToken string) map[string]any {
	return map[string]any{
		"op": 2,
		"d": map[string]any{
			"token":   "QQBot " + strings.TrimSpace(accessToken),
			"intents": qqOfficialGatewayIntents,
			"shard":   []int{0, 1},
			"properties": map[string]string{
				"$os":      stdruntime.GOOS,
				"$browser": "myclaw",
				"$device":  "myclaw",
			},
		},
	}
}

func readGatewayHello(conn *websocket.Conn) (time.Duration, error) {
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return 0, fmt.Errorf("读取 QQ Gateway Hello 失败: %w", err)
	}
	var envelope eventEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return 0, fmt.Errorf("解析 QQ Gateway Hello 失败: %w", err)
	}
	if envelope.Op != opHello {
		return 0, fmt.Errorf("QQ Gateway 首包不是 Hello(op=%d)", envelope.Op)
	}
	var payload gatewayHelloPayload
	if err := json.Unmarshal(envelope.D, &payload); err != nil {
		return 0, fmt.Errorf("解析 QQ Gateway Hello 数据失败: %w", err)
	}
	if payload.HeartbeatInterval <= 0 {
		return 0, errors.New("QQ Gateway Hello 缺少 heartbeat_interval")
	}
	return time.Duration(payload.HeartbeatInterval) * time.Millisecond, nil
}

func writeGatewayJSON(conn *websocket.Conn, writeMu *sync.Mutex, payload any) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	return conn.WriteJSON(payload)
}

func (r *Runtime) emitMessage(message MessageEvent) {
	r.mu.RLock()
	handler := r.messageHandler
	r.mu.RUnlock()
	if handler != nil {
		go handler(message)
	}
}
