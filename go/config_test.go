package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestListConfigsSortsNamesAndIgnoresDirectories(t *testing.T) {
	app, _, _ := newTestApplication(t)
	writeConfigFile(t, app, "beta")
	writeConfigFile(t, app, "alpha")
	if err := os.Mkdir(filepath.Join(app.paths.ConfigDir, "nested"), 0755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	if err := os.WriteFile(filepath.Join(app.paths.ConfigDir, "notes.txt"), []byte("x"), 0644); err != nil {
		t.Fatalf("write notes: %v", err)
	}

	configs, err := app.listConfigs()
	if err != nil {
		t.Fatalf("listConfigs() error = %v", err)
	}

	want := []string{"alpha", "beta"}
	if !reflect.DeepEqual(configs, want) {
		t.Fatalf("listConfigs() = %v, want %v", configs, want)
	}
}

func TestActiveConfigNameWithSymlink(t *testing.T) {
	app, _, _ := newTestApplication(t)
	target := writeConfigFile(t, app, "default")

	if err := os.Symlink(target, app.paths.ActiveConfig); err != nil {
		t.Fatalf("symlink active config: %v", err)
	}

	if got := app.activeConfigName(); got != "default" {
		t.Fatalf("activeConfigName() = %q, want default", got)
	}
}

func TestActiveConfigNameWithRegularFile(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}

	if got := app.activeConfigName(); got != "default" {
		t.Fatalf("activeConfigName() = %q, want default", got)
	}
}

func TestUseConfigCreatesActiveSymlink(t *testing.T) {
	app, _, _ := newTestApplication(t)
	expected := writeConfigFile(t, app, "work")

	if err := app.useConfig("work"); err != nil {
		t.Fatalf("useConfig() error = %v", err)
	}

	target, err := os.Readlink(app.paths.ActiveConfig)
	if err != nil {
		t.Fatalf("read active symlink: %v", err)
	}

	if target != expected {
		t.Fatalf("active symlink = %q, want %q", target, expected)
	}
}

func TestUseConfigMissingFile(t *testing.T) {
	app, _, _ := newTestApplication(t)
	writeConfigFile(t, app, "default")

	err := app.useConfig("missing")
	if err == nil {
		t.Fatal("useConfig() expected error for missing config")
	}

	if !strings.Contains(err.Error(), "missing") {
		t.Fatalf("unexpected error: %v", err)
	}
}
