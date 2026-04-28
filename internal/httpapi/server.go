package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"myclaw/internal/app"
)

type Server struct {
	service *app.Service
	mux     *http.ServeMux
}

type vaultPutRequest struct {
	Name        string `json:"name"`
	Value       string `json:"value"`
	Password    string `json:"password"`
	Description string `json:"description"`
}

type vaultRevealRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type providerUnlockRequest struct {
	DefaultPassword   string            `json:"defaultPassword,omitempty"`
	ProviderPasswords map[string]string `json:"providerPasswords,omitempty"`
}

type qqOfficialUnlockRequest struct {
	AppSecretPassword string `json:"appSecretPassword"`
	BotSecretPassword string `json:"botSecretPassword,omitempty"`
}

type qqOfficialSendRequest struct {
	OpenID      string `json:"openid,omitempty"`
	GroupOpenID string `json:"groupOpenid,omitempty"`
	ChannelID   string `json:"channelId,omitempty"`
	Content     string `json:"content"`
	MsgID       string `json:"msgId,omitempty"`
	EventID     string `json:"eventId,omitempty"`
	MsgSeq      int    `json:"msgSeq,omitempty"`
}

func NewServer(service *app.Service) *Server {
	server := &Server{
		service: service,
		mux:     http.NewServeMux(),
	}
	server.routes()
	return server
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/mode", s.handleMode)
	s.mux.HandleFunc("GET /api/v1/config/effective", s.handleEffectiveConfig)
	s.mux.HandleFunc("PUT /api/v1/config/system", s.handleSystemUpdate)
	s.mux.HandleFunc("PUT /api/v1/config/user", s.handleUserUpdate)
	s.mux.HandleFunc("GET /api/v1/vault/items", s.handleVaultList)
	s.mux.HandleFunc("POST /api/v1/vault/items", s.handleVaultPut)
	s.mux.HandleFunc("POST /api/v1/vault/reveal", s.handleVaultReveal)
	s.mux.HandleFunc("POST /api/v1/providers/unlock", s.handleProvidersUnlock)
	s.mux.HandleFunc("GET /api/v1/plugins", s.handlePlugins)
	s.mux.HandleFunc("GET /api/v1/channels", s.handleChannels)
	s.mux.HandleFunc("GET /api/v1/channels/qq-official/status", s.handleQQOfficialStatus)
	s.mux.HandleFunc("POST /api/v1/channels/qq-official/unlock", s.handleQQOfficialUnlock)
	s.mux.HandleFunc("POST /api/v1/channels/qq-official/callback", s.handleQQOfficialCallback)
	s.mux.HandleFunc("POST /api/v1/channels/qq-official/messages/c2c", s.handleQQOfficialSendC2C)
	s.mux.HandleFunc("POST /api/v1/channels/qq-official/messages/group", s.handleQQOfficialSendGroup)
	s.mux.HandleFunc("POST /api/v1/channels/qq-official/messages/channel", s.handleQQOfficialSendChannel)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"mode":   s.service.Mode(),
	})
}

func (s *Server) handleMode(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"current":     s.service.Mode(),
		"futureModes": []string{"multi-tenant"},
	})
}

func (s *Server) handleEffectiveConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.service.EffectiveConfig())
}

func (s *Server) handleSystemUpdate(w http.ResponseWriter, r *http.Request) {
	var patch app.SystemPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	state, err := s.service.UpdateSystem(patch)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "system config updated",
		"state":   state,
	})
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) {
	var patch app.UserPatch
	if err := decodeJSON(r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	state, err := s.service.UpdateUser(patch)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "user config updated",
		"state":   state,
	})
}

func (s *Server) handleVaultList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.service.ListSecrets(),
	})
}

func (s *Server) handleVaultPut(w http.ResponseWriter, r *http.Request) {
	var req vaultPutRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.service.PutSecret(req.Name, req.Value, req.Password, req.Description); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"message": "secret stored",
	})
}

func (s *Server) handleVaultReveal(w http.ResponseWriter, r *http.Request) {
	var req vaultRevealRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	value, err := s.service.RevealSecret(req.Name, req.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":  req.Name,
		"value": value,
	})
}

func (s *Server) handleProvidersUnlock(w http.ResponseWriter, r *http.Request) {
	var req providerUnlockRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	statuses, err := s.service.UnlockProviders(req.DefaultPassword, req.ProviderPasswords)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message":   "provider secrets unlocked",
		"providers": statuses,
	})
}

func (s *Server) handlePlugins(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.service.ListPlugins(),
	})
}

func (s *Server) handleChannels(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.service.ListChannels(),
	})
}

func (s *Server) handleQQOfficialStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.service.QQOfficialStatus())
}

func (s *Server) handleQQOfficialUnlock(w http.ResponseWriter, r *http.Request) {
	var req qqOfficialUnlockRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	status, err := s.service.UnlockQQOfficial(req.AppSecretPassword, req.BotSecretPassword)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "qq official secrets unlocked",
		"status":  status,
	})
}

func (s *Server) handleQQOfficialCallback(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("读取 QQ 官方 webhook 请求失败: %w", err))
		return
	}
	statusCode, payload, err := s.service.HandleQQOfficialCallback(r.Header, body)
	if err != nil {
		if payload != nil {
			writeJSON(w, statusCode, payload)
			return
		}
		writeError(w, statusCode, err)
		return
	}
	writeJSON(w, statusCode, payload)
}

func (s *Server) handleQQOfficialSendC2C(w http.ResponseWriter, r *http.Request) {
	var req qqOfficialSendRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := s.service.SendQQOfficialC2CMessage(r.Context(), req.OpenID, req.Content, req.MsgID, req.EventID, req.MsgSeq)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "qq official c2c message sent",
		"result":  result,
	})
}

func (s *Server) handleQQOfficialSendGroup(w http.ResponseWriter, r *http.Request) {
	var req qqOfficialSendRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := s.service.SendQQOfficialGroupMessage(r.Context(), req.GroupOpenID, req.Content, req.MsgID, req.EventID, req.MsgSeq)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "qq official group message sent",
		"result":  result,
	})
}

func (s *Server) handleQQOfficialSendChannel(w http.ResponseWriter, r *http.Request) {
	var req qqOfficialSendRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	result, err := s.service.SendQQOfficialChannelMessage(r.Context(), req.ChannelID, req.Content, req.MsgID, req.EventID, req.MsgSeq)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"message": "qq official channel message sent",
		"result":  result,
	})
}

func decodeJSON(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("请求体无效: %w", err)
	}
	if decoder.More() {
		return errors.New("请求体只能包含一个 JSON 对象")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]any{
		"error": err.Error(),
	})
}
