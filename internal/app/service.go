package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"myclaw/internal/config"
	"myclaw/internal/llm"
	"myclaw/internal/model"
	"myclaw/internal/plugin"
	"myclaw/internal/qqofficial"
	"myclaw/internal/store"
	"myclaw/internal/vault"
)

var qqMentionPattern = regexp.MustCompile(`<@[^>]+>`)

type Service struct {
	home            string
	repo            *store.Repository
	vault           *vault.Store
	registry        *plugin.Registry
	qqOfficial      *qqofficial.Runtime
	llmClient       *llm.Client
	providerMu      sync.RWMutex
	providerSecrets map[string]string
}

type SystemPatch struct {
	DefaultProvider *string                 `json:"defaultProvider,omitempty"`
	DefaultModel    *string                 `json:"defaultModel,omitempty"`
	MaxTokens       *int                    `json:"maxTokens,omitempty"`
	MaxConcurrency  *int                    `json:"maxConcurrency,omitempty"`
	AllowedChannels []string                `json:"allowedChannels,omitempty"`
	PluginDirs      []string                `json:"pluginDirs,omitempty"`
	SkillDirs       []string                `json:"skillDirs,omitempty"`
	Providers       []model.ProviderConfig  `json:"providers,omitempty"`
	QQOfficial      *model.QQOfficialConfig `json:"qqOfficial,omitempty"`
}

type UserPatch struct {
	DisplayName     *string           `json:"displayName,omitempty"`
	RuntimePrompt   *string           `json:"runtimePrompt,omitempty"`
	PreferredSkills []string          `json:"preferredSkills,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

type ProviderUnlockStatus struct {
	Name         string `json:"name"`
	APIKeySecret string `json:"apiKeySecret"`
	Unlocked     bool   `json:"unlocked"`
}

func New(home string) (*Service, error) {
	absHome, err := filepath.Abs(home)
	if err != nil {
		return nil, fmt.Errorf("解析工作目录失败: %w", err)
	}

	dataDir := filepath.Join(absHome, "data")
	pluginsDir := filepath.Join(absHome, "plugins")
	skillDir := filepath.Join(absHome, "skillhub")
	for _, dir := range []string{absHome, dataDir, pluginsDir, skillDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}

	defaults := config.DefaultState(absHome)
	repo, err := store.NewRepository(filepath.Join(dataDir, "state.json"), defaults)
	if err != nil {
		return nil, err
	}
	vaultStore, err := vault.NewStore(filepath.Join(dataDir, "vault.json"))
	if err != nil {
		return nil, err
	}
	currentState := repo.Current()
	service := &Service{
		home:            absHome,
		repo:            repo,
		vault:           vaultStore,
		registry:        plugin.NewRegistry(),
		qqOfficial:      qqofficial.NewRuntime(config.NormalizeSystem(currentState.System).QQOfficial),
		llmClient:       llm.NewClient(),
		providerSecrets: map[string]string{},
	}
	service.qqOfficial.SetMessageHandler(func(event qqofficial.MessageEvent) {
		service.processQQOfficialMessage(event)
	})
	if err := config.ValidateSystem(currentState.System); err != nil {
		return nil, err
	}
	if err := service.refreshPlugins(); err != nil {
		return nil, err
	}
	return service, nil
}

func (s *Service) Home() string {
	return s.home
}

func (s *Service) Mode() model.Mode {
	return s.repo.Current().Mode
}

func (s *Service) EffectiveConfig() model.EffectiveConfig {
	return config.Effective(s.repo.Current())
}

func (s *Service) RawState() model.State {
	return s.repo.Current()
}

func (s *Service) UpdateSystem(patch SystemPatch) (model.State, error) {
	state, err := s.repo.Update(func(state *model.State) error {
		if state.Mode != model.ModeSingle {
			return errors.New("当前仅支持 single 模式")
		}
		if patch.DefaultProvider != nil {
			state.System.DefaultProvider = *patch.DefaultProvider
		}
		if patch.DefaultModel != nil {
			state.System.DefaultModel = *patch.DefaultModel
		}
		if patch.MaxTokens != nil {
			state.System.MaxTokens = *patch.MaxTokens
		}
		if patch.MaxConcurrency != nil {
			state.System.MaxConcurrency = *patch.MaxConcurrency
		}
		if patch.AllowedChannels != nil {
			state.System.AllowedChannels = patch.AllowedChannels
		}
		if patch.PluginDirs != nil {
			state.System.PluginDirs = patch.PluginDirs
		}
		if patch.SkillDirs != nil {
			state.System.SkillDirs = patch.SkillDirs
		}
		if patch.Providers != nil {
			state.System.Providers = patch.Providers
		}
		if patch.QQOfficial != nil {
			state.System.QQOfficial = *patch.QQOfficial
		}
		state.System = config.NormalizeSystem(state.System)
		if err := config.ValidateSystem(state.System); err != nil {
			return err
		}
		state.UpdatedAt = time.Now().UTC()
		return nil
	})
	if err != nil {
		return model.State{}, err
	}
	s.qqOfficial.Configure(state.System.QQOfficial)
	s.qqOfficial.StartGatewayLoop()
	s.clearUnlockedProviderSecrets()
	if err := s.refreshPlugins(); err != nil {
		return model.State{}, err
	}
	return state, nil
}

func (s *Service) UpdateUser(patch UserPatch) (model.State, error) {
	state, err := s.repo.Update(func(state *model.State) error {
		if patch.DisplayName != nil {
			state.User.DisplayName = *patch.DisplayName
		}
		if patch.RuntimePrompt != nil {
			state.User.RuntimePrompt = *patch.RuntimePrompt
		}
		if patch.PreferredSkills != nil {
			state.User.PreferredSkills = patch.PreferredSkills
		}
		if patch.Metadata != nil {
			state.User.Metadata = patch.Metadata
		}
		state.User = config.NormalizeUser(state.User)
		state.UpdatedAt = time.Now().UTC()
		return nil
	})
	if err != nil {
		return model.State{}, err
	}
	return state, nil
}

func (s *Service) ListSecrets() []model.SecretMetadata {
	return s.vault.List()
}

func (s *Service) PutSecret(name, value, password, description string) error {
	return s.vault.Put(name, value, password, description)
}

func (s *Service) RevealSecret(name, password string) (string, error) {
	return s.vault.Reveal(name, password)
}

func (s *Service) ListPlugins() []model.PluginDescriptor {
	return s.registry.Plugins()
}

func (s *Service) ListChannels() []model.ChannelDescriptor {
	allowed := make(map[string]struct{})
	for _, ch := range s.EffectiveConfig().AllowedChannels {
		allowed[ch] = struct{}{}
	}
	channels := s.registry.Channels()
	filtered := make([]model.ChannelDescriptor, 0, len(channels))
	for _, channel := range channels {
		if len(allowed) == 0 {
			filtered = append(filtered, channel)
			continue
		}
		if _, ok := allowed[channel.Type]; ok {
			filtered = append(filtered, channel)
		}
	}
	return filtered
}

func (s *Service) QQOfficialStatus() model.QQOfficialStatus {
	s.qqOfficial.Configure(s.EffectiveConfig().QQOfficial)
	return s.qqOfficial.Status()
}

func (s *Service) UnlockQQOfficial(appSecretPassword, botSecretPassword string) (model.QQOfficialStatus, error) {
	cfg := s.EffectiveConfig().QQOfficial
	if !cfg.Enabled {
		return model.QQOfficialStatus{}, errors.New("QQ 官方机器人尚未启用")
	}
	if cfg.AppSecretSecret == "" {
		return model.QQOfficialStatus{}, errors.New("QQ 官方机器人未配置 appSecretSecret")
	}
	appSecret, err := s.vault.Reveal(cfg.AppSecretSecret, appSecretPassword)
	if err != nil {
		return model.QQOfficialStatus{}, fmt.Errorf("解锁 QQ 官方 app secret 失败: %w", err)
	}
	botSecretPassword = choosePassword(botSecretPassword, appSecretPassword)
	botSecret, err := s.vault.Reveal(cfg.BotSecretSecret, botSecretPassword)
	if err != nil {
		return model.QQOfficialStatus{}, fmt.Errorf("解锁 QQ 官方 bot secret 失败: %w", err)
	}
	s.qqOfficial.Configure(cfg)
	s.qqOfficial.Unlock(appSecret, botSecret)
	s.qqOfficial.StartGatewayLoop()
	return s.qqOfficial.Status(), nil
}

func (s *Service) UnlockProviders(defaultPassword string, providerPasswords map[string]string) ([]ProviderUnlockStatus, error) {
	cfg := s.EffectiveConfig()
	unlockedSecrets := make(map[string]string)
	statuses := make([]ProviderUnlockStatus, 0, len(cfg.Providers))
	for _, provider := range cfg.Providers {
		if !provider.Enabled || strings.TrimSpace(provider.APIKeySecret) == "" {
			continue
		}
		password := strings.TrimSpace(defaultPassword)
		if providerPasswords != nil {
			password = choosePassword(strings.TrimSpace(providerPasswords[provider.Name]), password)
			password = choosePassword(strings.TrimSpace(providerPasswords[provider.APIKeySecret]), password)
		}
		if password == "" {
			return nil, fmt.Errorf("provider %s 缺少 vault password", provider.Name)
		}
		apiKey, err := s.vault.Reveal(provider.APIKeySecret, password)
		if err != nil {
			return nil, fmt.Errorf("解锁 provider %s 失败: %w", provider.Name, err)
		}
		unlockedSecrets[provider.APIKeySecret] = strings.TrimSpace(apiKey)
		statuses = append(statuses, ProviderUnlockStatus{
			Name:         provider.Name,
			APIKeySecret: provider.APIKeySecret,
			Unlocked:     true,
		})
	}
	if len(unlockedSecrets) == 0 {
		return []ProviderUnlockStatus{}, nil
	}
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	for secretName, value := range unlockedSecrets {
		s.providerSecrets[secretName] = value
	}
	return statuses, nil
}

func (s *Service) HandleQQOfficialCallback(headers http.Header, body []byte) (int, any, error) {
	cfg := s.EffectiveConfig().QQOfficial
	if !cfg.Enabled {
		return http.StatusServiceUnavailable, nil, errors.New("QQ 官方机器人尚未启用")
	}
	s.qqOfficial.Configure(cfg)
	result, err := s.qqOfficial.HandleCallbackEvent(headers, body)
	if result.Message != nil {
		event := *result.Message
		go s.processQQOfficialMessage(event)
	}
	return result.StatusCode, result.Payload, err
}

func (s *Service) SendQQOfficialC2CMessage(ctx context.Context, openid, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	cfg := s.EffectiveConfig().QQOfficial
	if !cfg.Enabled {
		return nil, errors.New("QQ 官方机器人尚未启用")
	}
	s.qqOfficial.Configure(cfg)
	return s.qqOfficial.SendC2CText(ctx, openid, content, msgID, eventID, msgSeq)
}

func (s *Service) SendQQOfficialGroupMessage(ctx context.Context, groupOpenID, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	cfg := s.EffectiveConfig().QQOfficial
	if !cfg.Enabled {
		return nil, errors.New("QQ 官方机器人尚未启用")
	}
	s.qqOfficial.Configure(cfg)
	return s.qqOfficial.SendGroupText(ctx, groupOpenID, content, msgID, eventID, msgSeq)
}

func (s *Service) SendQQOfficialChannelMessage(ctx context.Context, channelID, content, msgID, eventID string, msgSeq int) (map[string]any, error) {
	cfg := s.EffectiveConfig().QQOfficial
	if !cfg.Enabled {
		return nil, errors.New("QQ 官方机器人尚未启用")
	}
	s.qqOfficial.Configure(cfg)
	return s.qqOfficial.SendChannelText(ctx, channelID, content, msgID, eventID, msgSeq)
}

func (s *Service) refreshPlugins() error {
	cfg := s.EffectiveConfig()
	return s.registry.Reload(cfg.PluginDirs)
}

func (s *Service) processQQOfficialMessage(event qqofficial.MessageEvent) {
	log.Printf("qq official inbound event=%s type=%s chat=%s openid=%s group=%s channel=%s contentLen=%d",
		event.EventID, event.EventType, event.ChatType, event.OpenID, event.GroupOpenID, event.ChannelID, len(event.Content))
	if event.AuthorBot {
		log.Printf("qq official skip bot-authored event %s", event.EventID)
		return
	}
	prompt := normalizeQQOfficialContent(event.Content)
	if prompt == "" {
		log.Printf("qq official empty prompt after normalize for event %s (raw=%q)", event.EventID, event.Content)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply, err := s.generateQQOfficialReply(ctx, event, prompt)
	if err != nil {
		s.qqOfficial.RecordAutoReplyError(fmt.Errorf("auto reply llm failed: %w", err))
		log.Printf("qq official auto reply failed for event %s (%s): %v", event.EventID, event.EventType, err)
		return
	}
	reply = strings.TrimSpace(reply)
	if reply == "" {
		log.Printf("qq official empty model reply for event %s", event.EventID)
		return
	}
	log.Printf("qq official model reply ready for event %s, length=%d", event.EventID, len(reply))
	if _, err := s.sendQQOfficialReply(ctx, event, reply); err != nil {
		s.qqOfficial.RecordAutoReplyError(fmt.Errorf("auto reply send failed: %w", err))
		log.Printf("qq official send reply failed for event %s (%s): %v", event.EventID, event.EventType, err)
		return
	}
	log.Printf("qq official auto reply delivered for event %s", event.EventID)
}

func (s *Service) generateQQOfficialReply(ctx context.Context, event qqofficial.MessageEvent, prompt string) (string, error) {
	cfg := s.EffectiveConfig()
	provider, err := findProvider(cfg.DefaultProvider, cfg.Providers)
	if err != nil {
		return "", err
	}
	apiKey, err := s.unlockedProviderSecret(provider.APIKeySecret)
	if err != nil {
		return "", err
	}
	return s.llmClient.GenerateReply(ctx, llm.ChatRequest{
		ProviderType: provider.Type,
		BaseURL:      provider.BaseURL,
		APIKey:       apiKey,
		Model:        cfg.DefaultModel,
		SystemPrompt: buildQQOfficialSystemPrompt(cfg.RuntimePrompt, event),
		UserPrompt:   prompt,
		MaxTokens:    cfg.MaxTokens,
	})
}

func (s *Service) sendQQOfficialReply(ctx context.Context, event qqofficial.MessageEvent, reply string) (map[string]any, error) {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return nil, nil
	}
	switch event.ChatType {
	case qqofficial.ChatTypeC2C:
		return s.SendQQOfficialC2CMessage(ctx, event.OpenID, reply, event.MessageID, event.EventID, 1)
	case qqofficial.ChatTypeGroup:
		return s.SendQQOfficialGroupMessage(ctx, event.GroupOpenID, reply, event.MessageID, event.EventID, 1)
	case qqofficial.ChatTypeChannel:
		return s.SendQQOfficialChannelMessage(ctx, event.ChannelID, reply, event.MessageID, event.EventID, 1)
	default:
		return nil, fmt.Errorf("暂不支持的 QQ 官方会话类型: %s", event.ChatType)
	}
}

func (s *Service) unlockedProviderSecret(secretName string) (string, error) {
	secretName = strings.TrimSpace(secretName)
	if secretName == "" {
		return "", errors.New("provider 未配置 apiKeySecret")
	}
	s.providerMu.RLock()
	defer s.providerMu.RUnlock()
	value := strings.TrimSpace(s.providerSecrets[secretName])
	if value == "" {
		return "", fmt.Errorf("provider secret %s 尚未解锁", secretName)
	}
	return value, nil
}

func (s *Service) clearUnlockedProviderSecrets() {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	s.providerSecrets = map[string]string{}
}

func findProvider(name string, providers []model.ProviderConfig) (model.ProviderConfig, error) {
	name = strings.TrimSpace(name)
	for _, provider := range providers {
		if provider.Name != name {
			continue
		}
		if !provider.Enabled {
			return model.ProviderConfig{}, fmt.Errorf("default provider %s 当前未启用", name)
		}
		return provider, nil
	}
	return model.ProviderConfig{}, fmt.Errorf("default provider %s 不存在", name)
}

func buildQQOfficialSystemPrompt(runtimePrompt string, event qqofficial.MessageEvent) string {
	runtimePrompt = strings.TrimSpace(runtimePrompt)
	if runtimePrompt == "" {
		runtimePrompt = "你是单用户模式下的本地智能助手，优先保证稳定、简洁和可控。"
	}
	return runtimePrompt + "\n你当前通过 QQ 官方机器人与用户对话，请直接给出自然、简洁、可执行的中文回复，避免输出多余的系统说明。当前会话类型：" + string(event.ChatType) + "。"
}

func normalizeQQOfficialContent(content string) string {
	content = qqMentionPattern.ReplaceAllString(content, " ")
	content = strings.ReplaceAll(content, "\u00a0", " ")
	return strings.TrimSpace(content)
}

func choosePassword(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}
