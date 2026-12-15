package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetWritebackEnabledPersists(t *testing.T) {
	t.Setenv("GUTTER_WRITEBACK", "") // an inherited value would override the file
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte("port: 9090\n"), 0644)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.WritebackDisabled {
		t.Fatal("writeback must default to off")
	}
	if err := cfg.SetWritebackEnabled(true); err != nil {
		t.Fatal(err)
	}
	cfg2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.WritebackDisabled {
		t.Error("WritebackDisabled = true after reload, want false")
	}
}

func TestWritebackEnvLocked(t *testing.T) {
	t.Setenv("GUTTER_WRITEBACK", "")
	path := filepath.Join(t.TempDir(), "config.yaml")
	os.WriteFile(path, []byte("port: 9090\n"), 0644)
	cfg, _ := Load(path)
	if cfg.WritebackEnvLocked() {
		t.Error("locked without the env var")
	}
	t.Setenv("GUTTER_WRITEBACK", "false")
	cfg, _ = Load(path)
	if !cfg.WritebackEnvLocked() {
		t.Error("not locked with GUTTER_WRITEBACK set")
	}
}
