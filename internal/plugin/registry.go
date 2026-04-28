package plugin

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"myclaw/internal/model"
)

var manifestCandidates = map[string]struct{}{
	"plugin.json":   {},
	"manifest.json": {},
	"skill.json":    {},
}

type Registry struct {
	mu       sync.RWMutex
	plugins  []model.PluginDescriptor
	channels []model.ChannelDescriptor
}

func NewRegistry() *Registry {
	return &Registry{
		channels: []model.ChannelDescriptor{
			{
				Name:         "QQ 默认通道",
				Type:         "qq",
				Protocol:     "onebot-v11",
				Description:  "当前保留的 OneBot v11 QQ 占位通道，适合未来插件式接入。",
				Builtin:      true,
				Capabilities: []string{"send_message", "receive_message", "event_callback"},
			},
			{
				Name:         "QQ 官方机器人",
				Type:         "qq-official",
				Protocol:     "qq-bot-webhook",
				Description:  "基于 q.qq.com / bot.q.qq.com 官方机器人开放平台的内建通道。",
				Builtin:      true,
				Capabilities: []string{"event_callback", "verify_signature", "access_token", "send_message"},
			},
		},
	}
}

func (r *Registry) Reload(pluginDirs []string) error {
	plugins := make([]model.PluginDescriptor, 0)
	for _, dir := range pluginDirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建插件目录失败: %w", err)
		}
		if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if _, ok := manifestCandidates[strings.ToLower(d.Name())]; !ok {
				return nil
			}
			plugin, err := parseManifest(path)
			if err != nil {
				return fmt.Errorf("解析插件 %s 失败: %w", path, err)
			}
			plugins = append(plugins, plugin)
			return nil
		}); err != nil {
			return err
		}
	}
	sort.Slice(plugins, func(i, j int) bool {
		return plugins[i].Name < plugins[j].Name
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.plugins = plugins
	return nil
}

func (r *Registry) Plugins() []model.PluginDescriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]model.PluginDescriptor, len(r.plugins))
	copy(out, r.plugins)
	return out
}

func (r *Registry) Channels() []model.ChannelDescriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]model.ChannelDescriptor, len(r.channels))
	copy(out, r.channels)
	return out
}

func parseManifest(path string) (model.PluginDescriptor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return model.PluginDescriptor{}, err
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return model.PluginDescriptor{}, err
	}
	name := firstString(raw, "name", "id")
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
	}
	version := firstString(raw, "version")
	if version == "" {
		version = "0.1.0"
	}
	kind := firstString(raw, "type", "kind")
	if kind == "" {
		kind = "plugin"
	}
	entry := firstString(raw, "entry", "main")
	if entry == "" {
		entry = "main"
	}
	channel := firstString(raw, "channel", "defaultChannel")
	capabilities := firstSlice(raw, "capabilities", "tools", "commands")

	return model.PluginDescriptor{
		Name:         name,
		Version:      version,
		Type:         kind,
		Entry:        entry,
		Channel:      channel,
		Capabilities: capabilities,
		Source:       path,
	}, nil
}

func firstString(raw map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := raw[key]; ok {
			if s, ok := value.(string); ok {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func firstSlice(raw map[string]any, keys ...string) []string {
	for _, key := range keys {
		if value, ok := raw[key]; ok {
			list, ok := value.([]any)
			if !ok {
				continue
			}
			result := make([]string, 0, len(list))
			for _, item := range list {
				if s, ok := item.(string); ok {
					s = strings.TrimSpace(s)
					if s != "" {
						result = append(result, s)
					}
				}
			}
			return result
		}
	}
	return []string{}
}
