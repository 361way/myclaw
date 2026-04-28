package model

import "time"

type Mode string

const (
	ModeSingle      Mode = "single"
	ModeMultiTenant Mode = "multi-tenant"

	DefaultQQOfficialCallbackPath          = "/api/v1/channels/qq-official/callback"
	DefaultQQOfficialOpenAPIBaseURL        = "https://api.sgroup.qq.com"
	DefaultQQOfficialSandboxOpenAPIBaseURL = "https://sandbox.api.sgroup.qq.com"
	QQOfficialAccessTokenURL               = "https://bots.qq.com/app/getAppAccessToken"
)

type ProviderConfig struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	BaseURL      string   `json:"baseURL,omitempty"`
	APIKeySecret string   `json:"apiKeySecret,omitempty"`
	Models       []string `json:"models"`
	Enabled      bool     `json:"enabled"`
}

type QQOfficialConfig struct {
	Enabled         bool   `json:"enabled"`
	AppID           string `json:"appId"`
	AppSecretSecret string `json:"appSecretSecret,omitempty"`
	BotSecretSecret string `json:"botSecretSecret,omitempty"`
	CallbackPath    string `json:"callbackPath,omitempty"`
	OpenAPIBaseURL  string `json:"openAPIBaseURL,omitempty"`
	Sandbox         bool   `json:"sandbox"`
}

type SystemConfig struct {
	DefaultProvider string           `json:"defaultProvider"`
	DefaultModel    string           `json:"defaultModel"`
	MaxTokens       int              `json:"maxTokens"`
	MaxConcurrency  int              `json:"maxConcurrency"`
	AllowedChannels []string         `json:"allowedChannels"`
	PluginDirs      []string         `json:"pluginDirs"`
	SkillDirs       []string         `json:"skillDirs"`
	Providers       []ProviderConfig `json:"providers"`
	QQOfficial      QQOfficialConfig `json:"qqOfficial"`
}

type UserConfig struct {
	DisplayName     string            `json:"displayName"`
	RuntimePrompt   string            `json:"runtimePrompt"`
	PreferredSkills []string          `json:"preferredSkills"`
	Metadata        map[string]string `json:"metadata,omitempty"`
}

type State struct {
	Mode      Mode         `json:"mode"`
	System    SystemConfig `json:"system"`
	User      UserConfig   `json:"user"`
	UpdatedAt time.Time    `json:"updatedAt"`
}

type EffectiveConfig struct {
	Mode            Mode              `json:"mode"`
	DefaultProvider string            `json:"defaultProvider"`
	DefaultModel    string            `json:"defaultModel"`
	MaxTokens       int               `json:"maxTokens"`
	MaxConcurrency  int               `json:"maxConcurrency"`
	AllowedChannels []string          `json:"allowedChannels"`
	PluginDirs      []string          `json:"pluginDirs"`
	SkillDirs       []string          `json:"skillDirs"`
	Providers       []ProviderConfig  `json:"providers"`
	QQOfficial      QQOfficialConfig  `json:"qqOfficial"`
	DisplayName     string            `json:"displayName"`
	RuntimePrompt   string            `json:"runtimePrompt"`
	PreferredSkills []string          `json:"preferredSkills"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	LockedFields    []string          `json:"lockedFields"`
}

type QQOfficialStatus struct {
	Enabled              bool       `json:"enabled"`
	Configured           bool       `json:"configured"`
	Unlocked             bool       `json:"unlocked"`
	Sandbox              bool       `json:"sandbox"`
	AppID                string     `json:"appId,omitempty"`
	AppSecretSecret      string     `json:"appSecretSecret,omitempty"`
	BotSecretSecret      string     `json:"botSecretSecret,omitempty"`
	CallbackPath         string     `json:"callbackPath,omitempty"`
	OpenAPIBaseURL       string     `json:"openAPIBaseURL,omitempty"`
	AccessTokenExpiresAt *time.Time `json:"accessTokenExpiresAt,omitempty"`
	LastEventID          string     `json:"lastEventId,omitempty"`
	LastEventType        string     `json:"lastEventType,omitempty"`
	LastEventAt          *time.Time `json:"lastEventAt,omitempty"`
	LastError            string     `json:"lastError,omitempty"`
}

type SecretMetadata struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type SecretRecord struct {
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Salt        string    `json:"salt"`
	Nonce       string    `json:"nonce"`
	Ciphertext  string    `json:"ciphertext"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type PluginDescriptor struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Type         string   `json:"type"`
	Entry        string   `json:"entry"`
	Channel      string   `json:"channel,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Source       string   `json:"source"`
}

type ChannelDescriptor struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Protocol     string   `json:"protocol"`
	Description  string   `json:"description"`
	Builtin      bool     `json:"builtin"`
	Capabilities []string `json:"capabilities,omitempty"`
}
