package config

import (
	"strings"
	"testing"

	"myclaw/internal/model"
)

func TestEffectiveConfigKeepsLockedSystemFields(t *testing.T) {
	state := model.State{
		Mode: model.ModeSingle,
		System: model.SystemConfig{
			DefaultProvider: "openai",
			DefaultModel:    "gpt-4.1",
			MaxTokens:       4096,
			MaxConcurrency:  3,
			AllowedChannels: []string{"qq", "qq-official"},
			PluginDirs:      []string{"/plugins"},
			SkillDirs:       []string{"/skillhub"},
			Providers: []model.ProviderConfig{
				{
					Name:         "openai",
					Type:         "openai",
					BaseURL:      "https://api.openai.com/v1",
					APIKeySecret: "openai.apiKey",
					Models:       []string{"gpt-4.1", "gpt-4.1-mini"},
					Enabled:      true,
				},
			},
			QQOfficial: model.QQOfficialConfig{
				Enabled:         true,
				AppID:           "1024",
				AppSecretSecret: "qqofficial.appSecret",
				BotSecretSecret: "qqofficial.botSecret",
				CallbackPath:    model.DefaultQQOfficialCallbackPath,
				OpenAPIBaseURL:  model.DefaultQQOfficialSandboxOpenAPIBaseURL,
				Sandbox:         true,
			},
		},
		User: model.UserConfig{
			DisplayName:     "jerry",
			RuntimePrompt:   "local mode",
			PreferredSkills: []string{"demo"},
			Metadata:        map[string]string{"profile": "single"},
		},
	}

	effective := Effective(state)
	if effective.DefaultModel != "gpt-4.1" {
		t.Fatalf("expected default model to stay system-owned, got %s", effective.DefaultModel)
	}
	if effective.DefaultProvider != "openai" {
		t.Fatalf("expected default provider to stay system-owned, got %s", effective.DefaultProvider)
	}
	if effective.DisplayName != "jerry" {
		t.Fatalf("expected displayName from user config, got %s", effective.DisplayName)
	}
	if len(effective.Providers) != 1 {
		t.Fatalf("expected provider list in effective config, got %d", len(effective.Providers))
	}
	if !effective.QQOfficial.Enabled || effective.QQOfficial.AppID != "1024" {
		t.Fatalf("expected qqOfficial config in effective config, got %+v", effective.QQOfficial)
	}
	if len(effective.LockedFields) == 0 {
		t.Fatal("expected locked fields to be exposed")
	}
}

func TestValidateSystemRejectsUnknownDefaultProvider(t *testing.T) {
	cfg := model.SystemConfig{
		DefaultProvider: "anthropic",
		DefaultModel:    "claude-3-7-sonnet",
		MaxTokens:       4096,
		MaxConcurrency:  2,
		AllowedChannels: []string{"qq", "qq-official"},
		PluginDirs:      []string{"/plugins"},
		SkillDirs:       []string{"/skillhub"},
		Providers: []model.ProviderConfig{
			{
				Name:         "openai",
				Type:         "openai",
				APIKeySecret: "openai.apiKey",
				Models:       []string{"gpt-4.1-mini"},
				Enabled:      true,
			},
		},
	}

	err := ValidateSystem(cfg)
	if err == nil || !strings.Contains(err.Error(), "defaultProvider anthropic 不存在") {
		t.Fatalf("expected defaultProvider validation error, got %v", err)
	}
}

func TestValidateSystemRejectsDuplicateProvider(t *testing.T) {
	cfg := model.SystemConfig{
		DefaultProvider: "openai",
		DefaultModel:    "gpt-4.1-mini",
		MaxTokens:       4096,
		MaxConcurrency:  2,
		AllowedChannels: []string{"qq", "qq-official"},
		PluginDirs:      []string{"/plugins"},
		SkillDirs:       []string{"/skillhub"},
		Providers: []model.ProviderConfig{
			{Name: "openai", Type: "openai", Models: []string{"gpt-4.1-mini"}, Enabled: true},
			{Name: "openai", Type: "openai", Models: []string{"gpt-4.1"}, Enabled: true},
		},
	}

	err := ValidateSystem(cfg)
	if err == nil || !strings.Contains(err.Error(), "provider openai 重复") {
		t.Fatalf("expected duplicate provider validation error, got %v", err)
	}
}

func TestValidateSystemRejectsEnabledQQOfficialWithoutAppID(t *testing.T) {
	cfg := model.SystemConfig{
		DefaultProvider: "openai",
		DefaultModel:    "gpt-4.1-mini",
		MaxTokens:       4096,
		MaxConcurrency:  2,
		AllowedChannels: []string{"qq", "qq-official"},
		PluginDirs:      []string{"/plugins"},
		SkillDirs:       []string{"/skillhub"},
		Providers: []model.ProviderConfig{
			{Name: "openai", Type: "openai", Models: []string{"gpt-4.1-mini"}, Enabled: true},
		},
		QQOfficial: model.QQOfficialConfig{
			Enabled:         true,
			AppSecretSecret: "qqofficial.appSecret",
			BotSecretSecret: "qqofficial.botSecret",
		},
	}

	err := ValidateSystem(cfg)
	if err == nil || !strings.Contains(err.Error(), "qqOfficial.appId 不能为空") {
		t.Fatalf("expected qqOfficial appId validation error, got %v", err)
	}
}
