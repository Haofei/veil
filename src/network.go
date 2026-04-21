package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type downloadMetrics struct {
	WrittenBytes int64
	Elapsed      time.Duration
}

func defaultDownloadURL(bytes int) string {
	return fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", bytes)
}

func normalizeProxyHost(proxyAddr string) string {
	return strings.TrimPrefix(proxyAddr, "socks5://")
}

func splitProxyEndpoint(proxyAddr string) (string, string) {
	host := normalizeProxyHost(proxyAddr)
	parsedHost, parsedPort, err := net.SplitHostPort(host)
	if err == nil && parsedHost != "" && parsedPort != "" {
		return parsedHost, parsedPort
	}

	return "127.0.0.1", "1080"
}

func proxyHTTPClient(proxyAddr string, timeout time.Duration) *http.Client {
	proxyURL := &url.URL{Scheme: "socks5", Host: normalizeProxyHost(proxyAddr)}

	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
			DialContext: (&net.Dialer{
				Timeout: 10 * time.Second,
			}).DialContext,
		},
		Timeout: timeout,
	}
}

func fetchString(client *http.Client, rawURL string) (string, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("unexpected status: %s", resp.Status)
	}

	return strings.TrimSpace(string(data)), nil
}

func fetchStatus(client *http.Client, rawURL string) (int, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return 0, err
	}

	return resp.StatusCode, nil
}

func fetchLatency(client *http.Client, rawURL string) (time.Duration, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return 0, err
	}

	return time.Since(start), nil
}

func runDownloadTest(client *http.Client, rawURL string) (downloadMetrics, error) {
	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout(client))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return downloadMetrics{}, err
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return downloadMetrics{}, err
	}
	defer resp.Body.Close()

	written, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		return downloadMetrics{}, err
	}

	return downloadMetrics{WrittenBytes: written, Elapsed: time.Since(start)}, nil
}

func downloadTimeout(client *http.Client) time.Duration {
	if client != nil && client.Timeout > 0 {
		return client.Timeout
	}

	return 60 * time.Second
}

func (m downloadMetrics) sizeMB() float64 {
	return float64(m.WrittenBytes) / 1048576
}

func (m downloadMetrics) speedBPS() float64 {
	if m.Elapsed <= 0 {
		return 0
	}

	return float64(m.WrittenBytes) / m.Elapsed.Seconds()
}

func (m downloadMetrics) speedMBPS() float64 {
	return m.speedBPS() / 1048576
}

func (m downloadMetrics) speedMbps() float64 {
	return m.speedBPS() * 8 / 1000000
}

func averageLatency(samples []time.Duration) (time.Duration, bool) {
	if len(samples) == 0 {
		return 0, false
	}

	var total time.Duration
	for _, sample := range samples {
		total += sample
	}

	return total / time.Duration(len(samples)), true
}
