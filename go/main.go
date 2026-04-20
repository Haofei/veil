package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultConfig = "config.json"
	defaultProxy  = "127.0.0.1:1080"
)

var (
	homeDir   string
	config    string
	proxy     string
	pidFile   string
	logFile   string
)

func init() {
	homeDir, _ = os.UserHomeDir()
	vpnDir := filepath.Join(homeDir, "vpn")
	config = filepath.Join(vpnDir, defaultConfig)
	proxy = defaultProxy
	pidFile = filepath.Join(vpnDir, "vpn.pid")
	logFile = filepath.Join(vpnDir, "vpn.log")
}

// ── 工具函数 ──────────────────────────────────────────

func readPid() (int, error) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, err
	}
	return pid, nil
}

func isRunning() bool {
	pid, err := readPid()
	if err != nil {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

func ensureRunning() {
	if !isRunning() {
		fmt.Println("VPN 未运行，正在启动...")
		startCmd()
		time.Sleep(1 * time.Second)
	}
}

func checkXray() error {
	_, err := exec.LookPath("xray")
	if err != nil {
		fmt.Println("错误: xray 未安装")
		fmt.Println()
		fmt.Println("安装方式 (选一个):")
		fmt.Println("  brew install xray")
		fmt.Println("  bash -c \"$(curl -L https://github.com/XTLS/Xray-install/raw/main/install-release.sh)\" @ install")
		return fmt.Errorf("xray 未安装")
	}
	return nil
}

func proxyHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(parseProxyURL()),
			DialContext: (&net.Dialer{
				Timeout: 10 * time.Second,
			}).DialContext,
		},
		Timeout: 60 * time.Second,
	}
}

func parseProxyURL() *url.URL {
	// socks5://127.0.0.1:1080
	host := proxy
	if strings.HasPrefix(host, "socks5://") {
		host = strings.TrimPrefix(host, "socks5://")
	}
	return &url.URL{Scheme: "socks5", Host: host}
}

// ── 主命令 ──────────────────────────────────────────

func startCmd() {
	if err := checkXray(); err != nil {
		os.Exit(1)
	}

	if isRunning() {
		pid, _ := readPid()
		fmt.Printf("VPN 已在运行 (PID %d)\n", pid)
		os.Exit(1)
	}

	if _, err := os.Stat(config); os.IsNotExist(err) {
		fmt.Printf("错误: 配置文件不存在 %s\n", config)
		os.Exit(1)
	}

	fmt.Println("正在启动 VPN...")

	logF, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		fmt.Printf("错误: 无法打开日志文件 %s\n", logFile)
		os.Exit(1)
	}
	defer logF.Close()

	cmd := exec.Command("xray", "run", "-c", config)
	cmd.Stdout = logF
	cmd.Stderr = logF

	if err := cmd.Start(); err != nil {
		fmt.Printf("启动失败: %v\n", err)
		os.Exit(1)
	}

	pid := cmd.Process.Pid
	os.WriteFile(pidFile, []byte(strconv.Itoa(pid)), 0644)

	// 等待确认进程存活
	time.Sleep(2 * time.Second)
	if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
		fmt.Printf("启动失败，查看日志: %s\n", logFile)
		os.Remove(pidFile)
		os.Exit(1)
	}

	fmt.Printf("VPN 已启动 (PID %d)\n", pid)
	fmt.Printf("SOCKS5 代理: %s\n", proxy)
}

func stopCmd() {
	pid, err := readPid()
	if err != nil {
		fmt.Println("VPN 未运行")
		return
	}

	proc, err := os.FindProcess(pid)
	if err != nil {
		fmt.Println("VPN 未运行")
		os.Remove(pidFile)
		return
	}

	if proc.Signal(syscall.Signal(0)) != nil {
		fmt.Println("VPN 未运行 (残留 PID 已清理)")
		os.Remove(pidFile)
		return
	}

	proc.Signal(syscall.SIGTERM)
	fmt.Printf("VPN 已停止 (原 PID %d)\n", pid)
	os.Remove(pidFile)
}

func statusCmd() {
	if isRunning() {
		pid, _ := readPid()
		fmt.Printf("VPN 运行中 (PID %d)\n", pid)
		fmt.Printf("代理: socks5://%s\n", proxy)
	} else {
		fmt.Println("VPN 未运行")
		os.Remove(pidFile)
	}
}

func testCmd() {
	ensureRunning()
	fmt.Println("=== 连通性测试 ===")

	client := proxyHTTPClient()

	// 出口 IP
	fmt.Println()
	fmt.Println("--- 出口 IP ---")
	if ip, err := fetchString(client, "https://api.ipify.org", 10*time.Second); err == nil {
		fmt.Printf("出口 IP: %s\n", ip)
	} else {
		fmt.Println("获取 IP 失败")
		os.Exit(1)
	}

	// Google
	fmt.Println()
	fmt.Println("--- Google ---")
	if code, err := fetchStatus(client, "https://www.google.com", 10*time.Second); err == nil && code == 200 {
		fmt.Printf("Google: OK (%d)\n", code)
	} else {
		fmt.Printf("Google: FAIL (%v)\n", err)
	}

	// 延迟
	fmt.Println()
	fmt.Println("--- 延迟 ---")
	if latency, err := fetchLatency(client, "https://www.apple.com", 10*time.Second); err == nil {
		fmt.Printf("apple.com: %.3fs\n", latency.Seconds())
	} else {
		fmt.Println("apple.com: 超时")
	}
}

func speedCmd() {
	ensureRunning()
	fmt.Println("=== 测速 ===")

	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(parseProxyURL()),
			DialContext: (&net.Dialer{
				Timeout: 15 * time.Second,
			}).DialContext,
		},
		Timeout: 120 * time.Second,
	}

	// 延迟测试
	fmt.Println()
	fmt.Println("--- 延迟 (5次平均) ---")
	var total time.Duration
	for i := 1; i <= 5; i++ {
		lat, err := fetchLatency(client, "https://www.google.com", 10*time.Second)
		if err != nil {
			fmt.Printf("  #%d: 超时\n", i)
			continue
		}
		fmt.Printf("  #%d: %.3fs\n", i, lat.Seconds())
		total += lat
	}
	avg := total / 5
	fmt.Printf("  平均: %.3fs\n", avg.Seconds())

	// 下载测速
	fmt.Println()
	dlTest(client, "10MB", 10_000_000)
	dlTest(client, "50MB", 50_000_000)

	fmt.Println()
	fmt.Println("=== 汇总 ===")
	fmt.Printf("  平均延迟: %.3fs\n", avg.Seconds())
}

// ── 内部函数 ──────────────────────────────────────────

func dlTest(client *http.Client, label string, bytes int) {
	fmt.Printf("--- 下载 (%s) ---\n", label)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, "GET",
		fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", bytes), nil)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("  测试失败")
		return
	}
	defer resp.Body.Close()

	written, _ := io.Copy(io.Discard, resp.Body)
	elapsed := time.Since(start)

	sizeMB := float64(written) / 1048576
	speedBps := float64(written) / elapsed.Seconds()
	speedMB := speedBps / 1048576
	mbps := speedBps * 8 / 1048576

	fmt.Printf("  大小: %.1f MB | 速度: %.2f MB/s (%.1f Mbps) | 耗时: %.1fs\n",
		sizeMB, speedMB, mbps, elapsed.Seconds())
}

func fetchString(client *http.Client, url string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(data)), nil
}

func fetchStatus(client *http.Client, url string, timeout time.Duration) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func fetchLatency(client *http.Client, url string, timeout time.Duration) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return time.Since(start), nil
}

func printUsage() {
	fmt.Printf("用法: %s {start|stop|status|test|speed|restart}\n", os.Args[0])
	fmt.Println()
	fmt.Println("  start    启动代理")
	fmt.Println("  stop     停止代理")
	fmt.Println("  status   查看状态")
	fmt.Println("  test     测试连通性")
	fmt.Println("  speed    测速 (延迟 + 下载)")
	fmt.Println("  restart  重启代理")
}

// ── 入口 ──────────────────────────────────────────────

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	// 优雅处理信号
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		os.Exit(0)
	}()

	switch os.Args[1] {
	case "start":
		startCmd()
	case "stop":
		stopCmd()
	case "status":
		statusCmd()
	case "test":
		testCmd()
	case "speed":
		speedCmd()
	case "restart":
		stopCmd()
		time.Sleep(1 * time.Second)
		startCmd()
	default:
		printUsage()
		os.Exit(1)
	}
}
