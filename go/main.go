package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xtls/xray-core/common/cmdarg"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
)

const (
	defaultProxy = "127.0.0.1:1080"
)

var controlSocket = "/tmp/vpn-control.sock"

var (
	homeDir string
	config  string
	proxy   string
	pidFile string
	logFile string

	xrayInstance *core.Instance
	xrayMu       sync.Mutex
)

func init() {
	homeDir, _ = os.UserHomeDir()
	vpnDir := filepath.Join(homeDir, "vpn")
	config = filepath.Join(vpnDir, "config.json")
	proxy = defaultProxy
	pidFile = filepath.Join(vpnDir, "vpn.pid")
	logFile = filepath.Join(vpnDir, "vpn.log")
}

// ── Xray 进程内管理 ────────────────────────────────────

func startXray() error {
	if _, err := os.Stat(config); os.IsNotExist(err) {
		return fmt.Errorf("配置文件不存在 %s", config)
	}

	configFiles := cmdarg.Arg{config}
	cfg, err := core.LoadConfig("auto", configFiles)
	if err != nil {
		return fmt.Errorf("加载配置失败: %w", err)
	}

	instance, err := core.New(cfg)
	if err != nil {
		return fmt.Errorf("创建实例失败: %w", err)
	}

	if err := instance.Start(); err != nil {
		return fmt.Errorf("启动失败: %w", err)
	}

	xrayMu.Lock()
	xrayInstance = instance
	xrayMu.Unlock()

	os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0644)

	runtime.GC()
	debug.FreeOSMemory()

	return nil
}

func stopXray() {
	xrayMu.Lock()
	defer xrayMu.Unlock()
	if xrayInstance != nil {
		xrayInstance.Close()
		xrayInstance = nil
	}
	os.Remove(pidFile)
}

// ── 控制协议 (Unix Socket) ────────────────────────────
// 后台 VPN 进程监听 unix socket，CLI 通过它发命令

type ControlMsg struct {
	Action string `json:"action"` // status | stop
}

type ControlReply struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
}

func startControlListener() error {
	os.Remove(controlSocket)

	l, err := net.Listen("unix", controlSocket)
	if err != nil {
		return fmt.Errorf("控制 socket 监听失败: %w", err)
	}
	os.Chmod(controlSocket, 0600)

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go handleControlConn(conn)
		}
	}()

	return nil
}

func handleControlConn(conn net.Conn) {
	defer conn.Close()

	var msg ControlMsg
	if err := json.NewDecoder(conn).Decode(&msg); err != nil {
		return
	}

	switch msg.Action {
	case "status":
		xrayMu.Lock()
		running := xrayInstance != nil
		xrayMu.Unlock()
		reply := ControlReply{OK: true}
		if running {
			reply.Status = fmt.Sprintf("running (xray-core %s)", core.Version())
		} else {
			reply.Status = "stopped"
		}
		json.NewEncoder(conn).Encode(reply)

	case "stop":
		reply := ControlReply{OK: true, Status: "stopping"}
		json.NewEncoder(conn).Encode(reply)
		go func() {
			time.Sleep(100 * time.Millisecond)
			stopXray()
			os.Remove(controlSocket)
			os.Exit(0)
		}()
	}
}

func sendControl(msg ControlMsg) (ControlReply, error) {
	conn, err := net.DialTimeout("unix", controlSocket, 3*time.Second)
	if err != nil {
		return ControlReply{}, fmt.Errorf("VPN 未运行")
	}
	defer conn.Close()

	if err := json.NewEncoder(conn).Encode(msg); err != nil {
		return ControlReply{}, err
	}

	var reply ControlReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return ControlReply{}, err
	}
	return reply, nil
}

// ── 工具函数 ──────────────────────────────────────────

func isRunningViaControl() bool {
	_, err := sendControl(ControlMsg{Action: "status"})
	return err == nil
}

func ensureRunning() {
	if !isRunningViaControl() {
		fmt.Println("VPN 未运行，正在启动...")
		runDaemon()
		time.Sleep(2 * time.Second)
	}
}

func proxyHTTPClient(timeout time.Duration) *http.Client {
	host := proxy
	if strings.HasPrefix(host, "socks5://") {
		host = strings.TrimPrefix(host, "socks5://")
	}
	proxyURL := &url.URL{Scheme: "socks5", Host: host}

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

// ── Daemon 模式 (后台常驻) ─────────────────────────────

func runDaemon() {
	args := []string{os.Args[0], "_daemon"}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, _ = os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	cmd.Stderr = cmd.Stdout
	cmd.Start()
}

func daemonMain() {
	// 重定向 stdout/stderr 到日志
	logF, _ := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	os.Stdout = logF
	os.Stderr = logF

	fmt.Fprintf(logF, "\n=== VPN 启动 %s ===\n", time.Now().Format("2006-01-02 15:04:05"))

	if err := startXray(); err != nil {
		fmt.Fprintf(logF, "启动失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Fprintf(logF, "VPN 已启动 (xray-core %s)\n", core.Version())

	// 启动控制 socket
	if err := startControlListener(); err != nil {
		fmt.Fprintf(logF, "控制 socket 失败: %v\n", err)
		os.Exit(1)
	}

	// 等待信号或 stop 命令
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// 同时监控 xray 实例是否被关闭
	doneCh := make(chan struct{})
	go func() {
		// 简单轮询
		for {
			time.Sleep(1 * time.Second)
			xrayMu.Lock()
			running := xrayInstance != nil
			xrayMu.Unlock()
			if !running {
				doneCh <- struct{}{}
				return
			}
		}
	}()

	select {
	case sig := <-sigCh:
		fmt.Fprintf(logF, "收到信号: %v\n", sig)
	case <-doneCh:
		fmt.Fprintf(logF, "xray 实例已关闭\n")
	}

	stopXray()
	os.Remove(controlSocket)
}

// ── CLI 命令 ──────────────────────────────────────────

func startCmd() {
	if isRunningViaControl() {
		fmt.Println("VPN 已在运行")
		return
	}

	// 检查配置
	if _, err := os.Stat(config); os.IsNotExist(err) {
		fmt.Printf("错误: 配置文件不存在 %s\n", config)
		os.Exit(1)
	}

	runDaemon()
	time.Sleep(2 * time.Second)

	if isRunningViaControl() {
		reply, _ := sendControl(ControlMsg{Action: "status"})
		fmt.Printf("VPN 已启动 [%s]\n", reply.Status)
		fmt.Printf("SOCKS5 代理: %s\n", proxy)
	} else {
		fmt.Printf("启动失败，查看日志: %s\n", logFile)
		os.Exit(1)
	}
}

func stopCmd() {
	reply, err := sendControl(ControlMsg{Action: "stop"})
	if err != nil {
		fmt.Println("VPN 未运行")
		os.Remove(pidFile)
		return
	}
	if reply.OK {
		fmt.Println("VPN 已停止")
	}
	os.Remove(pidFile)
	time.Sleep(500 * time.Millisecond)
	os.Remove(controlSocket)
}

func statusCmd() {
	reply, err := sendControl(ControlMsg{Action: "status"})
	if err != nil {
		fmt.Println("VPN 未运行")
		os.Remove(pidFile)
		return
	}
	fmt.Printf("VPN 运行中 [%s]\n", reply.Status)
	fmt.Printf("代理: socks5://%s\n", proxy)
}

func testCmd() {
	ensureRunning()
	fmt.Println("=== 连通性测试 ===")

	client := proxyHTTPClient(15 * time.Second)

	fmt.Println()
	fmt.Println("--- 出口 IP ---")
	if ip, err := fetchString(client, "https://api.ipify.org"); err == nil {
		fmt.Printf("出口 IP: %s\n", ip)
	} else {
		fmt.Println("获取 IP 失败")
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("--- Google ---")
	if code, err := fetchStatus(client, "https://www.google.com"); err == nil && code == 200 {
		fmt.Printf("Google: OK (%d)\n", code)
	} else {
		fmt.Printf("Google: FAIL (%v)\n", err)
	}

	fmt.Println()
	fmt.Println("--- 延迟 ---")
	if latency, err := fetchLatency(client, "https://www.apple.com"); err == nil {
		fmt.Printf("apple.com: %.3fs\n", latency.Seconds())
	} else {
		fmt.Println("apple.com: 超时")
	}
}

func speedCmd() {
	ensureRunning()
	fmt.Println("=== 测速 ===")

	client := proxyHTTPClient(120 * time.Second)

	fmt.Println()
	fmt.Println("--- 延迟 (5次平均) ---")
	var total time.Duration
	for i := 1; i <= 5; i++ {
		lat, err := fetchLatency(client, "https://www.google.com")
		if err != nil {
			fmt.Printf("  #%d: 超时\n", i)
			continue
		}
		fmt.Printf("  #%d: %.3fs\n", i, lat.Seconds())
		total += lat
	}
	avg := total / 5
	fmt.Printf("  平均: %.3fs\n", avg.Seconds())

	fmt.Println()
	dlTest(client, "10MB", 10_000_000)
	dlTest(client, "50MB", 50_000_000)

	fmt.Println()
	fmt.Println("=== 汇总 ===")
	fmt.Printf("  平均延迟: %.3fs\n", avg.Seconds())
}

func versionCmd() {
	fmt.Printf("vpn 1.0.0 (xray-core %s)\n", core.Version())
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

func fetchString(client *http.Client, rawURL string) (string, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(data)), nil
}

func fetchStatus(client *http.Client, rawURL string) (int, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func fetchLatency(client *http.Client, rawURL string) (time.Duration, error) {
	req, _ := http.NewRequest("GET", rawURL, nil)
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
	fmt.Printf("用法: %s {start|stop|status|test|speed|restart|version}\n", os.Args[0])
	fmt.Println()
	fmt.Println("  start    启动代理 (后台常驻)")
	fmt.Println("  stop     停止代理")
	fmt.Println("  status   查看状态")
	fmt.Println("  test     测试连通性")
	fmt.Println("  speed    测速 (延迟 + 下载)")
	fmt.Println("  restart  重启代理")
	fmt.Println("  version  版本信息")
}

// ── 入口 ──────────────────────────────────────────────

func main() {
	// daemon 模式: 由 start 命令 fork 出来，后台常驻运行 xray
	if len(os.Args) >= 2 && os.Args[1] == "_daemon" {
		daemonMain()
		return
	}

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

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
	case "version":
		versionCmd()
	default:
		printUsage()
		os.Exit(1)
	}
}
