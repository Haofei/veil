package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newHTTPTestServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/ip", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("1.2.3.4\n"))
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(75 * time.Millisecond)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 2048))
	})
	return httptest.NewServer(mux)
}

func TestFetchStringTrimsWhitespace(t *testing.T) {
	server := newHTTPTestServer()
	defer server.Close()

	value, err := fetchString(server.Client(), server.URL+"/ip")
	if err != nil {
		t.Fatalf("fetchString() error = %v", err)
	}

	if value != "1.2.3.4" {
		t.Fatalf("fetchString() = %q, want 1.2.3.4", value)
	}
}

func TestFetchStatusReturnsHTTPCode(t *testing.T) {
	server := newHTTPTestServer()
	defer server.Close()

	status, err := fetchStatus(server.Client(), server.URL+"/status")
	if err != nil {
		t.Fatalf("fetchStatus() error = %v", err)
	}

	if status != http.StatusCreated {
		t.Fatalf("fetchStatus() = %d, want %d", status, http.StatusCreated)
	}
}

func TestFetchLatencyMeasuresElapsedTime(t *testing.T) {
	server := newHTTPTestServer()
	defer server.Close()

	latency, err := fetchLatency(server.Client(), server.URL+"/slow")
	if err != nil {
		t.Fatalf("fetchLatency() error = %v", err)
	}

	if latency < 75*time.Millisecond {
		t.Fatalf("fetchLatency() = %v, want >= 75ms", latency)
	}
}

func TestRunDownloadTest(t *testing.T) {
	server := newHTTPTestServer()
	defer server.Close()

	metrics, err := runDownloadTest(server.Client(), server.URL+"/download")
	if err != nil {
		t.Fatalf("runDownloadTest() error = %v", err)
	}

	if metrics.WrittenBytes != 2048 {
		t.Fatalf("WrittenBytes = %d, want 2048", metrics.WrittenBytes)
	}
	if metrics.Elapsed <= 0 {
		t.Fatalf("Elapsed = %v, want > 0", metrics.Elapsed)
	}
}

func TestAverageLatency(t *testing.T) {
	average, ok := averageLatency([]time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond})
	if !ok {
		t.Fatal("averageLatency() reported no samples")
	}

	if average != 200*time.Millisecond {
		t.Fatalf("averageLatency() = %v, want 200ms", average)
	}
}

func TestAverageLatencyNoSamples(t *testing.T) {
	average, ok := averageLatency(nil)
	if ok {
		t.Fatal("averageLatency(nil) should report no samples")
	}
	if average != 0 {
		t.Fatalf("averageLatency(nil) = %v, want 0", average)
	}
}

func TestProxyHTTPClientUsesSocksProxy(t *testing.T) {
	client := proxyHTTPClient("socks5://127.0.0.1:1080", 30*time.Second)

	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("expected *http.Transport")
	}

	req, err := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	proxyURL, err := transport.Proxy(req)
	if err != nil {
		t.Fatalf("transport.Proxy() error = %v", err)
	}

	if proxyURL.Scheme != "socks5" || proxyURL.Host != "127.0.0.1:1080" {
		t.Fatalf("proxy URL = %s, want socks5://127.0.0.1:1080", proxyURL.String())
	}
	if client.Timeout != 30*time.Second {
		t.Fatalf("Timeout = %v, want 30s", client.Timeout)
	}
}

func TestSplitProxyEndpoint(t *testing.T) {
	host, port := splitProxyEndpoint("socks5://127.0.0.1:1080")
	if host != "127.0.0.1" || port != "1080" {
		t.Fatalf("splitProxyEndpoint() = %s:%s, want 127.0.0.1:1080", host, port)
	}
}

func TestDownloadMetricsFormattingNumbers(t *testing.T) {
	metrics := downloadMetrics{WrittenBytes: 1024 * 1024, Elapsed: time.Second}
	if fmt.Sprintf("%.1f", metrics.sizeMB()) != "1.0" {
		t.Fatalf("sizeMB() = %.1f, want 1.0", metrics.sizeMB())
	}
	if !strings.HasPrefix(fmt.Sprintf("%.2f", metrics.speedMBPS()), "1.00") {
		t.Fatalf("speedMBPS() = %.2f, want close to 1.00", metrics.speedMBPS())
	}
}
