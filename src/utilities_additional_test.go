package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestListConfigsEnsureDirError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	brokenPath := filepath.Join(t.TempDir(), "configs-file")
	if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	app.paths.ConfigDir = brokenPath

	if _, err := app.listConfigs(); err == nil {
		t.Fatal("listConfigs() expected error")
	}
}

func TestUseConfigEnsureDirError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	brokenPath := filepath.Join(t.TempDir(), "configs-file")
	if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	app.paths.ConfigDir = brokenPath

	if err := app.useConfig("work"); err == nil {
		t.Fatal("useConfig() expected error")
	}
}

func TestUseConfigSymlinkError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	writeConfigFile(t, app, "work")
	app.paths.ActiveConfig = filepath.Join(t.TempDir(), "missing", "config.json")

	if err := app.useConfig("work"); err == nil {
		t.Fatal("useConfig() expected error")
	}
}

func TestUseConfigRenameError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	writeConfigFile(t, app, "work")
	activeDir := filepath.Join(t.TempDir(), "active-dir")
	if err := os.MkdirAll(activeDir, 0755); err != nil {
		t.Fatalf("mkdir active dir: %v", err)
	}
	app.paths.ActiveConfig = activeDir

	if err := app.useConfig("work"); err == nil {
		t.Fatal("useConfig() expected error")
	}
}

func TestTailFileStatError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "veil.log")
	if err := os.WriteFile(path, []byte("line\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open file: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}

	if _, err := tailFile(file, 1); err == nil {
		t.Fatal("tailFile() expected error")
	}
}

func TestTailFileReadAtError(t *testing.T) {
	directory, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open directory: %v", err)
	}
	defer directory.Close()

	if _, err := tailFile(directory, 1); err == nil {
		t.Fatal("tailFile() expected error")
	}
}

func TestFollowFileSeekErrorWithNilSleep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "veil.log")
	if err := os.WriteFile(path, []byte("line\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open file: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}

	if err := followFile(file, io.Discard, time.Millisecond, nil); err == nil {
		t.Fatal("followFile() expected error")
	}
}

func TestSplitProxyEndpointFallback(t *testing.T) {
	host, port := splitProxyEndpoint("bad-endpoint")
	if host != "127.0.0.1" || port != "1080" {
		t.Fatalf("splitProxyEndpoint() = %s:%s, want 127.0.0.1:1080", host, port)
	}
}

func TestFetchStringReadError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       errReadCloser{err: errors.New("read failed")},
		}, nil
	})}

	if _, err := fetchString(client, "https://example.com"); err == nil {
		t.Fatal("fetchString() expected error")
	}
}

func TestFetchStringRejectsNon2xx(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			Status:     "502 Bad Gateway",
			StatusCode: http.StatusBadGateway,
			Body:       io.NopCloser(strings.NewReader("bad gateway")),
		}, nil
	})}

	if _, err := fetchString(client, "https://example.com"); err == nil || !strings.Contains(err.Error(), "unexpected status") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFetchStatusTransportError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed")
	})}

	if _, err := fetchStatus(client, "https://example.com"); err == nil {
		t.Fatal("fetchStatus() expected error")
	}
}

func TestFetchStatusReadError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       errReadCloser{err: errors.New("copy failed")},
		}, nil
	})}

	if _, err := fetchStatus(client, "https://example.com"); err == nil || !strings.Contains(err.Error(), "copy failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFetchLatencyRequestError(t *testing.T) {
	if _, err := fetchLatency(http.DefaultClient, "://bad-url"); err == nil {
		t.Fatal("fetchLatency() expected error")
	}
}

func TestFetchLatencyReadError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       errReadCloser{err: errors.New("copy failed")},
		}, nil
	})}

	if _, err := fetchLatency(client, "https://example.com"); err == nil {
		t.Fatal("fetchLatency() expected error")
	}
}

func TestRunDownloadTestRequestError(t *testing.T) {
	if _, err := runDownloadTest(http.DefaultClient, "://bad-url"); err == nil {
		t.Fatal("runDownloadTest() expected error")
	}
}

func TestRunDownloadTestTransportError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed")
	})}

	if _, err := runDownloadTest(client, "https://example.com"); err == nil {
		t.Fatal("runDownloadTest() expected error")
	}
}

func TestRunDownloadTestReadError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       errReadCloser{err: errors.New("copy failed")},
		}, nil
	})}

	if _, err := runDownloadTest(client, "https://example.com"); err == nil {
		t.Fatal("runDownloadTest() expected error")
	}
}

func TestDownloadTimeoutDefault(t *testing.T) {
	if downloadTimeout(&http.Client{}) != 60*time.Second {
		t.Fatalf("downloadTimeout() = %v, want 60s", downloadTimeout(&http.Client{}))
	}
}

func TestSpeedBPSZeroElapsed(t *testing.T) {
	metrics := downloadMetrics{WrittenBytes: 1024, Elapsed: 0}
	if metrics.speedBPS() != 0 {
		t.Fatalf("speedBPS() = %f, want 0", metrics.speedBPS())
	}
}

func TestEndpointFromConfigServerSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trojan.json")
	data := `{"outbounds":[{"protocol":"trojan","settings":{"servers":[{"address":"127.0.0.1","port":8443}]}}]}`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	endpoint, err := endpointFromConfig(path)
	if err != nil {
		t.Fatalf("endpointFromConfig() error = %v", err)
	}
	if endpoint != "127.0.0.1:8443" {
		t.Fatalf("endpointFromConfig() = %q, want 127.0.0.1:8443", endpoint)
	}
}

func TestEndpointFromConfigReadError(t *testing.T) {
	if _, err := endpointFromConfig(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("endpointFromConfig() expected error")
	}
}

func TestEndpointFromConfigJSONError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(path, []byte(`{"outbounds":`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := endpointFromConfig(path); err == nil {
		t.Fatal("endpointFromConfig() expected error")
	}
}

func TestEndpointFromConfigSettingsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid-settings.json")
	data := `{"outbounds":[{"protocol":"vless","settings":{"vnext":"bad"}}]}`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := endpointFromConfig(path); err == nil {
		t.Fatal("endpointFromConfig() expected error")
	}
}

func TestPingConfigDialError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().(*net.TCPAddr)
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}

	configPath := filepath.Join(t.TempDir(), "ping.json")
	data := []byte(strings.ReplaceAll(`{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"127.0.0.1","port":PORT}]}}]}`, "PORT", fmt.Sprintf("%d", addr.Port)))
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := pingConfig(configPath); err == nil {
		t.Fatal("pingConfig() expected error")
	}
}
