package config

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"myclaw/internal/model"
)

var allowedProviderTypes = map[string]struct{}{
	"openai":       {},
	"azure-openai": {},
	"anthropic":    {},
	"google":       {},
	"deepseek":     {},
	"custom":       {},
}

func DefaultState(home string) model.State {
	pluginsDir := filepath.Join(home, "plugins")
	skillDir := filepath.Join(home, "skillhub")
	providers := defaultProviders()

	return model.State{
		Mode: model.ModeSingle,
		System: model.SystemConfig{
			DefaultProvider: "openai",
			DefaultModel:    "gpt-4.1-mini",
			MaxTokens:       16000,
			MaxConcurrency:  2,
			AllowedChannels: []string{"qq", "qq-official"},
			PluginDirs:      []string{pluginsDir},
			SkillDirs:       []string{skillDir},
			Providers:       providers,
			QQOfficial: model.QQOfficialConfig{
				Enabled:        false,
				CallbackPath:   model.DefaultQQOfficialCallbackPath,
				OpenAPIBaseURL: model.DefaultQQOfficialSandboxOpenAPIBaseURL,
				Sandbox:        true,
			},
		},
		User: model.UserConfig{
			DisplayName:     "local-user",
			RuntimePrompt:   "你是单用户模式下的本地智能助手，优先保证稳定、简洁和可控。",
			PreferredSkills: []string{},
			Metadata: map[string]string{
				"profile": "single-user",
			},
		},
		UpdatedAt: time.Now().UTC(),
	}
}

func NormalizeSystem(cfg model.SystemConfig) model.SystemConfig {
	cfg.DefaultProvider = strings.TrimSpace(cfg.DefaultProvider)
	cfg.DefaultModel = strings.TrimSpace(cfg.DefaultModel)
	cfg.Providers = normalizeProviders(cfg.Providers)
	if len(cfg.Providers) == 0 {
		cfg.Providers = defaultProviders()
	}
	if cfg.DefaultProvider == "" {
		cfg.DefaultProvider = firstEnabledProvider(cfg.Providers)
	}
	if cfg.DefaultProvider == "" && len(cfg.Providers) > 0 {
		cfg.DefaultProvider = cfg.Providers[0].Name
	}
	if cfg.DefaultModel == "" {
		cfg.DefaultModel = firstModelForProvider(cfg.DefaultProvider, cfg.Providers)
	}
	if cfg.DefaultModel == "" {
		cfg.DefaultModel = "gpt-4.1-mini"
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 16000
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 1
	}
	cfg.QQOfficial = normalizeQQOfficial(cfg.QQOfficial)
	cfg.AllowedChannels = normalizeStringSlice(cfg.AllowedChannels)
	if len(cfg.AllowedChannels) == 0 {
		cfg.AllowedChannels = []string{"qq", "qq-official"}
	}
	if cfg.QQOfficial.Enabled {
		cfg.AllowedChannels = appendIfMissing(cfg.AllowedChannels, "qq-official")
	}
	cfg.PluginDirs = normalizeStringSlice(cfg.PluginDirs)
	cfg.SkillDirs = normalizeStringSlice(cfg.SkillDirs)
	return cfg
}

func ValidateSystem(cfg model.SystemConfig) error {
	cfg = NormalizeSystem(cfg)
	if cfg.DefaultProvider == "" {
		return fmt.Errorf("defaultProvider 不能为空")
	}

	seen := make(map[string]struct{}, len(cfg.Providers))
	defaultFound := false
	for _, provider := range cfg.Providers {
		if provider.Name == "" {
			return fmt.Errorf("provider name 不能为空")
		}
		if _, exists := seen[provider.Name]; exists {
			return fmt.Errorf("provider %s 重复", provider.Name)
		}
		seen[provider.Name] = struct{}{}
		if _, ok := allowedProviderTypes[provider.Type]; !ok {
			return fmt.Errorf("provider %s 的 type %s 不支持", provider.Name, provider.Type)
		}
		if provider.Enabled && len(provider.Models) == 0 {
			return fmt.Errorf("provider %s 启用时至少需要配置一个模型", provider.Name)
		}
		if provider.Name == cfg.DefaultProvider {
			defaultFound = true
			if !provider.Enabled {
				return fmt.Errorf("defaultProvider %s 当前未启用", provider.Name)
			}
			if len(provider.Models) > 0 && !slices.Contains(provider.Models, cfg.DefaultModel) {
				return fmt.Errorf("defaultModel %s 不在 provider %s 的模型列表中", cfg.DefaultModel, provider.Name)
			}
		}
	}
	if !defaultFound {
		return fmt.Errorf("defaultProvider %s 不存在", cfg.DefaultProvider)
	}
	if err := validateQQOfficial(cfg.QQOfficial); err != nil {
		return err
	}
	return nil
}

func NormalizeUser(cfg model.UserConfig) model.UserConfig {
	cfg.DisplayName = strings.TrimSpace(cfg.DisplayName)
	if cfg.DisplayName == "" {
		cfg.DisplayName = "local-user"
	}
	cfg.RuntimePrompt = strings.TrimSpace(cfg.RuntimePrompt)
	cfg.PreferredSkills = normalizeStringSlice(cfg.PreferredSkills)
	if cfg.Metadata == nil {
		cfg.Metadata = map[string]string{}
	}
	for k, v := range cfg.Metadata {
		trimmedKey := strings.TrimSpace(k)
		cfg.Metadata[trimmedKey] = strings.TrimSpace(v)
		if trimmedKey != k {
			delete(cfg.Metadata, k)
		}
	}
	return cfg
}

func Effective(state model.State) model.EffectiveConfig {
	system := NormalizeSystem(state.System)
	user := NormalizeUser(state.User)

	return model.EffectiveConfig{
		Mode:            state.Mode,
		DefaultProvider: system.DefaultProvider,
		DefaultModel:    system.DefaultModel,
		MaxTokens:       system.MaxTokens,
		MaxConcurrency:  system.MaxConcurrency,
		AllowedChannels: append([]string{}, system.AllowedChannels...),
		PluginDirs:      append([]string{}, system.PluginDirs...),
		SkillDirs:       append([]string{}, system.SkillDirs...),
		Providers:       copyProviders(system.Providers),
		QQOfficial:      system.QQOfficial,
		DisplayName:     user.DisplayName,
		RuntimePrompt:   user.RuntimePrompt,
		PreferredSkills: append([]string{}, user.PreferredSkills...),
		Metadata:        copyMap(user.Metadata),
		LockedFields:    []string{"defaultProvider", "defaultModel", "maxTokens", "maxConcurrency", "allowedChannels", "providers", "qqOfficial"},
	}
}

func normalizeProviders(input []model.ProviderConfig) []model.ProviderConfig {
	if len(input) == 0 {
		return []model.ProviderConfig{}
	}
	result := make([]model.ProviderConfig, 0, len(input))
	for _, provider := range input {
		provider.Name = strings.TrimSpace(provider.Name)
		provider.Type = strings.ToLower(strings.TrimSpace(provider.Type))
		provider.BaseURL = strings.TrimSpace(provider.BaseURL)
		provider.APIKeySecret = strings.TrimSpace(provider.APIKeySecret)
		provider.Models = normalizeStringSlice(provider.Models)
		if provider.Type == "" {
			provider.Type = "custom"
		}
		result = append(result, provider)
	}
	return result
}

func normalizeQQOfficial(cfg model.QQOfficialConfig) model.QQOfficialConfig {
	cfg.AppID = strings.TrimSpace(cfg.AppID)
	cfg.AppSecretSecret = strings.TrimSpace(cfg.AppSecretSecret)
	cfg.BotSecretSecret = strings.TrimSpace(cfg.BotSecretSecret)
	if cfg.BotSecretSecret == "" {
		cfg.BotSecretSecret = cfg.AppSecretSecret
	}
	cfg.CallbackPath = strings.TrimSpace(cfg.CallbackPath)
	if cfg.CallbackPath == "" {
		cfg.CallbackPath = model.DefaultQQOfficialCallbackPath
	}
	if !strings.HasPrefix(cfg.CallbackPath, "/") {
		cfg.CallbackPath = "/" + cfg.CallbackPath
	}
	cfg.OpenAPIBaseURL = strings.TrimSpace(cfg.OpenAPIBaseURL)
	if cfg.OpenAPIBaseURL == "" {
		if cfg.Sandbox {
			cfg.OpenAPIBaseURL = model.DefaultQQOfficialSandboxOpenAPIBaseURL
		} else {
			cfg.OpenAPIBaseURL = model.DefaultQQOfficialOpenAPIBaseURL
		}
	}
	return cfg
}

func validateQQOfficial(cfg model.QQOfficialConfig) error {
	if !cfg.Enabled {
		return nil
	}
	if cfg.AppID == "" {
		return fmt.Errorf("qqOfficial.appId 不能为空")
	}
	if cfg.AppSecretSecret == "" {
		return fmt.Errorf("qqOfficial.appSecretSecret 不能为空")
	}
	if cfg.BotSecretSecret == "" {
		return fmt.Errorf("qqOfficial.botSecretSecret 不能为空")
	}
	if cfg.CallbackPath == "" {
		return fmt.Errorf("qqOfficial.callbackPath 不能为空")
	}
	if !strings.HasPrefix(cfg.OpenAPIBaseURL, "http://") && !strings.HasPrefix(cfg.OpenAPIBaseURL, "https://") {
		return fmt.Errorf("qqOfficial.openAPIBaseURL 必须以 http:// 或 https:// 开头")
	}
	return nil
}

func defaultProviders() []model.ProviderConfig {
	return []model.ProviderConfig{
		{
			Name:         "openai",
			Type:         "openai",
			BaseURL:      "https://api.openai.com/v1",
			APIKeySecret: "openai.apiKey",
			Models:       []string{"gpt-4.1-mini", "gpt-4.1", "gpt-4o-mini"},
			Enabled:      true,
		},
	}
}

func firstEnabledProvider(providers []model.ProviderConfig) string {
	for _, provider := range providers {
		if provider.Enabled {
			return provider.Name
		}
	}
	return ""
}

func firstModelForProvider(name string, providers []model.ProviderConfig) string {
	for _, provider := range providers {
		if provider.Name == name && len(provider.Models) > 0 {
			return provider.Models[0]
		}
	}
	return ""
}

func normalizeStringSlice(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, item := range values {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func appendIfMissing(values []string, target string) []string {
	if slices.Contains(values, target) {
		return values
	}
	return append(values, target)
}

func copyProviders(input []model.ProviderConfig) []model.ProviderConfig {
	if len(input) == 0 {
		return []model.ProviderConfig{}
	}
	out := make([]model.ProviderConfig, 0, len(input))
	for _, provider := range input {
		provider.Models = append([]string{}, provider.Models...)
		out = append(out, provider)
	}
	return out
}

func copyMap(input map[string]string) map[string]string {
	if len(input) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(input))
	for k, v := range input {
		out[k] = v
	}
	return out
}
