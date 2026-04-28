package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"myclaw/internal/config"
	"myclaw/internal/model"
)

type Repository struct {
	path  string
	mu    sync.RWMutex
	state model.State
}

func NewRepository(path string, defaults model.State) (*Repository, error) {
	repo := &Repository{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("创建状态目录失败: %w", err)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		defaults.System = config.NormalizeSystem(defaults.System)
		defaults.User = config.NormalizeUser(defaults.User)
		repo.state = defaults
		if err := repo.persist(defaults); err != nil {
			return nil, err
		}
		return repo, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取状态文件失败: %w", err)
	}
	if err := json.Unmarshal(data, &repo.state); err != nil {
		return nil, fmt.Errorf("解析状态文件失败: %w", err)
	}
	repo.state.System = config.NormalizeSystem(repo.state.System)
	repo.state.User = config.NormalizeUser(repo.state.User)
	return repo, nil
}

func (r *Repository) Current() model.State {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return cloneState(r.state)
}

func (r *Repository) Update(fn func(*model.State) error) (model.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := cloneState(r.state)
	if err := fn(&state); err != nil {
		return model.State{}, err
	}
	if err := r.persist(state); err != nil {
		return model.State{}, err
	}
	r.state = state
	return cloneState(r.state), nil
}

func (r *Repository) persist(state model.State) error {
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化状态失败: %w", err)
	}
	tmpPath := r.path + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		return fmt.Errorf("写入临时状态文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, r.path); err != nil {
		return fmt.Errorf("替换状态文件失败: %w", err)
	}
	return nil
}

func cloneState(state model.State) model.State {
	out := state
	out.System.AllowedChannels = append([]string(nil), state.System.AllowedChannels...)
	out.System.PluginDirs = append([]string(nil), state.System.PluginDirs...)
	out.System.SkillDirs = append([]string(nil), state.System.SkillDirs...)
	if len(state.System.Providers) > 0 {
		out.System.Providers = make([]model.ProviderConfig, 0, len(state.System.Providers))
		for _, provider := range state.System.Providers {
			provider.Models = append([]string(nil), provider.Models...)
			out.System.Providers = append(out.System.Providers, provider)
		}
	} else {
		out.System.Providers = []model.ProviderConfig{}
	}
	out.User.PreferredSkills = append([]string(nil), state.User.PreferredSkills...)
	if state.User.Metadata != nil {
		out.User.Metadata = make(map[string]string, len(state.User.Metadata))
		for k, v := range state.User.Metadata {
			out.User.Metadata[k] = v
		}
	}
	return out
}
