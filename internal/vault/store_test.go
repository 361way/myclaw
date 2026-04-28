package vault

import "testing"

func TestStorePutAndReveal(t *testing.T) {
	store, err := NewStore(t.TempDir() + "/vault.json")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if err := store.Put("model-key", "super-secret", "password123", "demo"); err != nil {
		t.Fatalf("put secret: %v", err)
	}
	value, err := store.Reveal("model-key", "password123")
	if err != nil {
		t.Fatalf("reveal secret: %v", err)
	}
	if value != "super-secret" {
		t.Fatalf("unexpected value: %s", value)
	}
	if _, err := store.Reveal("model-key", "bad-pass"); err == nil {
		t.Fatal("expected wrong password to fail")
	}
}
