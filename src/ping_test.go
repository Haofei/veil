package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEndpointFromConfigVNext(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "vnext.json")
	data := `{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"127.0.0.1","port":443}]}}]}`
	if err := os.WriteFile(configPath, []byte(data), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	endpoint, err := endpointFromConfig(configPath)
	if err != nil {
		t.Fatalf("endpointFromConfig() error = %v", err)
	}

	if endpoint != "127.0.0.1:443" {
		t.Fatalf("endpointFromConfig() = %q, want 127.0.0.1:443", endpoint)
	}
}

func TestEndpointFromConfigMissingOutbound(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "missing.json")
	if err := os.WriteFile(configPath, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, err := endpointFromConfig(configPath)
	if err == nil {
		t.Fatal("endpointFromConfig() expected error")
	}
	if !strings.Contains(err.Error(), "可测试") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPingConfig(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	defer listener.Close()

	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	addr := listener.Addr().(*net.TCPAddr)
	configPath := filepath.Join(t.TempDir(), "ping.json")
	data := fmt.Sprintf(`{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"127.0.0.1","port":%d}]}}]}`,
		addr.Port,
	)
	if err := os.WriteFile(configPath, []byte(data), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	latency, err := pingConfig(configPath)
	if err != nil {
		t.Fatalf("pingConfig() error = %v", err)
	}

	if latency <= 0 || latency > 5*time.Second {
		t.Fatalf("pingConfig() = %v, want a reasonable positive duration", latency)
	}
}
