package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"myclaw/internal/model"
)

type fileModel struct {
	Items map[string]model.SecretRecord `json:"items"`
}

type Store struct {
	path  string
	mu    sync.RWMutex
	items map[string]model.SecretRecord
}

func NewStore(path string) (*Store, error) {
	store := &Store{path: path, items: map[string]model.SecretRecord{}}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("创建 vault 目录失败: %w", err)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := store.persist(); err != nil {
			return nil, err
		}
		return store, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 vault 文件失败: %w", err)
	}
	var fm fileModel
	if err := json.Unmarshal(data, &fm); err != nil {
		return nil, fmt.Errorf("解析 vault 文件失败: %w", err)
	}
	if fm.Items != nil {
		store.items = fm.Items
	}
	return store, nil
}

func (s *Store) Put(name, value, password, description string) error {
	name = strings.TrimSpace(name)
	password = strings.TrimSpace(password)
	if name == "" {
		return errors.New("secret name 不能为空")
	}
	if value == "" {
		return errors.New("secret value 不能为空")
	}
	if len(password) < 8 {
		return errors.New("vault password 至少需要 8 位")
	}

	salt, err := randomBytes(16)
	if err != nil {
		return err
	}
	nonce, err := randomBytes(12)
	if err != nil {
		return err
	}
	key := argon2.IDKey([]byte(password), salt, 1, 64*1024, 4, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return fmt.Errorf("创建 cipher 失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return fmt.Errorf("创建 GCM 失败: %w", err)
	}
	ciphertext := aead.Seal(nil, nonce, []byte(value), []byte(name))

	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	record := model.SecretRecord{
		Name:        name,
		Description: strings.TrimSpace(description),
		Salt:        base64.StdEncoding.EncodeToString(salt),
		Nonce:       base64.StdEncoding.EncodeToString(nonce),
		Ciphertext:  base64.StdEncoding.EncodeToString(ciphertext),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if existing, ok := s.items[name]; ok {
		record.CreatedAt = existing.CreatedAt
	}
	s.items[name] = record
	return s.persist()
}

func (s *Store) Reveal(name, password string) (string, error) {
	s.mu.RLock()
	record, ok := s.items[strings.TrimSpace(name)]
	s.mu.RUnlock()
	if !ok {
		return "", errors.New("secret 不存在")
	}
	salt, err := base64.StdEncoding.DecodeString(record.Salt)
	if err != nil {
		return "", fmt.Errorf("解析 salt 失败: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(record.Nonce)
	if err != nil {
		return "", fmt.Errorf("解析 nonce 失败: %w", err)
	}
	ciphertext, err := base64.StdEncoding.DecodeString(record.Ciphertext)
	if err != nil {
		return "", fmt.Errorf("解析密文失败: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, 1, 64*1024, 4, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("创建 cipher 失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("创建 GCM 失败: %w", err)
	}
	plaintext, err := aead.Open(nil, nonce, ciphertext, []byte(record.Name))
	if err != nil {
		return "", errors.New("vault password 不正确或密文已损坏")
	}
	return string(plaintext), nil
}

func (s *Store) List() []model.SecretMetadata {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]model.SecretMetadata, 0, len(s.items))
	for _, item := range s.items {
		result = append(result, model.SecretMetadata{
			Name:        item.Name,
			Description: item.Description,
			CreatedAt:   item.CreatedAt,
			UpdatedAt:   item.UpdatedAt,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result
}

func (s *Store) persist() error {
	payload, err := json.MarshalIndent(fileModel{Items: s.items}, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 vault 失败: %w", err)
	}
	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		return fmt.Errorf("写入临时 vault 文件失败: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("替换 vault 文件失败: %w", err)
	}
	return nil
}

func randomBytes(size int) ([]byte, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("生成随机字节失败: %w", err)
	}
	return buf, nil
}
