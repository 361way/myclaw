package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegistryReload(t *testing.T) {
	tmpDir := t.TempDir()
	pluginDir := filepath.Join(tmpDir, "demo")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("mkdir plugin dir: %v", err)
	}
	manifest := []byte(`{"name":"demo","version":"1.0.0","entry":"main","channel":"qq","capabilities":["echo"]}`)
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), manifest, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	registry := NewRegistry()
	if err := registry.Reload([]string{tmpDir}); err != nil {
		t.Fatalf("reload registry: %v", err)
	}
	plugins := registry.Plugins()
	if len(plugins) != 1 {
		t.Fatalf("expected 1 plugin, got %d", len(plugins))
	}
	if plugins[0].Name != "demo" {
		t.Fatalf("unexpected plugin name: %s", plugins[0].Name)
	}
}
