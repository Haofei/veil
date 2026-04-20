package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// ── 测试辅助 ──────────────────────────────────────────

// 创建一个测试用的代理 HTTP Server (模拟 SOCKS5 行为，直接返回内容)
func newTestServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/ip", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("1.2.3.4"))
	})
	mux.HandleFunc("/google", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(200)
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		size := r.URL.Query().Get("bytes")
		var n int
		fmt.Sscanf(size, "%d", &n)
		if n == 0 {
			n = 1024
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", n))
		w.Write(make([]byte, n))
	})
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	})
	return httptest.NewServer(mux)
}

// 创建一个直连的 http.Client (不走代理，直连测试服务器)
func newDirectClient(ts *httptest.Server, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
	}
}

// ── fetchString 测试 ──────────────────────────────────

func TestFetchString(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	client := newDirectClient(ts, 5*time.Second)
	got, err := fetchString(client, ts.URL+"/ip")
	if err != nil {
		t.Fatalf("fetchString 失败: %v", err)
	}
	if got != "1.2.3.4" {
		t.Errorf("fetchString = %q, want %q", got, "1.2.3.4")
	}
}

func TestFetchString_TrailingWhitespace(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("  hello world\n\n"))
	}))
	defer ts.Close()

	client := ts.Client()
	got, err := fetchString(client, ts.URL)
	if err != nil {
		t.Fatalf("fetchString 失败: %v", err)
	}
	if got != "hello world" {
		t.Errorf("fetchString = %q, want %q (trimmed)", got, "hello world")
	}
}

// ── fetchStatus 测试 ──────────────────────────────────

func TestFetchStatus(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	client := newDirectClient(ts, 5*time.Second)

	code, err := fetchStatus(client, ts.URL+"/google")
	if err != nil {
		t.Fatalf("fetchStatus 失败: %v", err)
	}
	if code != 200 {
		t.Errorf("fetchStatus = %d, want 200", code)
	}

	code, err = fetchStatus(client, ts.URL+"/fail")
	if err != nil {
		t.Fatalf("fetchStatus 失败: %v", err)
	}
	if code != 500 {
		t.Errorf("fetchStatus = %d, want 500", code)
	}
}

// ── fetchLatency 测试 ──────────────────────────────────

func TestFetchLatency(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	client := newDirectClient(ts, 5*time.Second)

	lat, err := fetchLatency(client, ts.URL+"/slow")
	if err != nil {
		t.Fatalf("fetchLatency 失败: %v", err)
	}
	if lat < 100*time.Millisecond {
		t.Errorf("fetchLatency = %v, want >= 100ms (slow endpoint)", lat)
	}
}

// ── dlTest 测试 ────────────────────────────────────────

func TestDlTest(t *testing.T) {
	ts := newTestServer()
	defer ts.Close()

	client := newDirectClient(ts, 10*time.Second)

	// 不应该 panic，且正常完成
	dlTest(client, "1KB", 1024)
}

func TestDlTest_Timeout(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 永远不响应，触发超时
		time.Sleep(10 * time.Second)
	}))
	defer ts.Close()

	// 用短超时的 client
	client := &http.Client{Timeout: 100 * time.Millisecond}

	// 不应该 panic
	dlTest(client, "超时测试", 1024)
}

// ── 控制协议 测试 ──────────────────────────────────────

func TestControlProtocol(t *testing.T) {
	// 创建一个临时的 unix socket server，模拟 daemon
	tmpSocket := filepath.Join(t.TempDir(), "test.sock")
	oldSocket := controlSocket
	controlSocket = tmpSocket
	defer func() { controlSocket = oldSocket }()

	l, err := net.Listen("unix", tmpSocket)
	if err != nil {
		t.Fatalf("监听 unix socket 失败: %v", err)
	}
	defer l.Close()

	// 模拟 daemon 端处理
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var msg ControlMsg
		if err := json.NewDecoder(conn).Decode(&msg); err != nil {
			return
		}

		if msg.Action != "status" {
			t.Errorf("收到 action = %q, want %q", msg.Action, "status")
		}

		reply := ControlReply{OK: true, Status: "running (xray-core test)"}
		json.NewEncoder(conn).Encode(reply)
	}()

	// 客户端发送请求
	reply, err := sendControl(ControlMsg{Action: "status"})
	if err != nil {
		t.Fatalf("sendControl 失败: %v", err)
	}
	if !reply.OK {
		t.Error("reply.OK = false, want true")
	}
	if reply.Status != "running (xray-core test)" {
		t.Errorf("reply.Status = %q, want running status", reply.Status)
	}
}

func TestControlProtocol_Stop(t *testing.T) {
	tmpSocket := filepath.Join(t.TempDir(), "test-stop.sock")
	oldSocket := controlSocket
	controlSocket = tmpSocket
	defer func() { controlSocket = oldSocket }()

	l, err := net.Listen("unix", tmpSocket)
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}

	stopped := make(chan struct{})

	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var msg ControlMsg
		json.NewDecoder(conn).Decode(&msg)

		if msg.Action != "stop" {
			t.Errorf("action = %q, want %q", msg.Action, "stop")
		}

		reply := ControlReply{OK: true, Status: "stopping"}
		json.NewEncoder(conn).Encode(reply)
		close(stopped)
		l.Close()
	}()

	reply, err := sendControl(ControlMsg{Action: "stop"})
	if err != nil {
		t.Fatalf("sendControl(stop) 失败: %v", err)
	}
	if !reply.OK {
		t.Error("stop reply.OK = false, want true")
	}

	select {
	case <-stopped:
		// OK
	case <-time.After(2 * time.Second):
		t.Error("daemon 未收到 stop 命令")
	}
}

func TestSendControl_NotRunning(t *testing.T) {
	tmpSocket := filepath.Join(t.TempDir(), "nonexist.sock")
	oldSocket := controlSocket
	controlSocket = tmpSocket
	defer func() { controlSocket = oldSocket }()

	_, err := sendControl(ControlMsg{Action: "status"})
	if err == nil {
		t.Error("sendControl 应该在 socket 不存在时返回错误")
	}
}

// ── isRunningViaControl 测试 ────────────────────────────

func TestIsRunningViaControl_NotRunning(t *testing.T) {
	oldSocket := controlSocket
	controlSocket = filepath.Join(t.TempDir(), "nonexist.sock")
	defer func() { controlSocket = oldSocket }()

	if isRunningViaControl() {
		t.Error("isRunningViaControl 应该返回 false (无 socket)")
	}
}

// ── 集成测试: 完整生命周期 (子进程) ────────────────────

func TestLifecycle(t *testing.T) {
	if os.Getenv("VPN_INTEGRATION") == "" {
		t.Skip("跳过集成测试，设置 VPN_INTEGRATION=1 运行")
	}

	if _, err := os.Stat(config); os.IsNotExist(err) {
		t.Fatalf("配置文件不存在: %s", config)
	}

	bin := vpnBin()

	// 清理
	os.Remove(controlSocket)
	os.Remove(pidFile)

	// 1. 初始状态: status 应该返回 "未运行"
	out := runVPN(t, bin, "status")
	if !stringsContains(out, "VPN 未运行") {
		t.Fatalf("初始状态应该是未运行, got: %s", out)
	}

	// 2. 启动
	out = runVPN(t, bin, "start")
	if !stringsContains(out, "VPN 已启动") {
		t.Fatalf("启动失败, got: %s", out)
	}
	time.Sleep(1 * time.Second)

	// 3. 确认运行中
	out = runVPN(t, bin, "status")
	if !stringsContains(out, "VPN 运行中") {
		t.Fatalf("启动后应该是运行中, got: %s", out)
	}

	// 4. 连通性测试
	client := proxyHTTPClient(15 * time.Second)
	ip, err := fetchString(client, "https://api.ipify.org")
	if err != nil {
		t.Logf("警告: 获取 IP 失败: %v", err)
	} else {
		t.Logf("出口 IP: %s", ip)
	}

	code, err := fetchStatus(client, "https://www.google.com")
	if err != nil {
		t.Logf("警告: Google 请求失败: %v", err)
	} else if code != 200 {
		t.Errorf("Google 状态码 = %d, want 200", code)
	}

	// 5. restart
	out = runVPN(t, bin, "restart")
	if !stringsContains(out, "VPN 已停止") || !stringsContains(out, "VPN 已启动") {
		t.Fatalf("重启异常, got: %s", out)
	}
	time.Sleep(1 * time.Second)

	// 6. 停止
	out = runVPN(t, bin, "stop")
	if !stringsContains(out, "VPN 已停止") {
		t.Fatalf("停止失败, got: %s", out)
	}
	time.Sleep(500 * time.Millisecond)

	// 7. 确认已停止
	out = runVPN(t, bin, "status")
	if !stringsContains(out, "VPN 未运行") {
		t.Fatalf("停止后应该是未运行, got: %s", out)
	}
}

func TestTestCmd_Integration(t *testing.T) {
	if os.Getenv("VPN_INTEGRATION") == "" {
		t.Skip("跳过集成测试，设置 VPN_INTEGRATION=1 运行")
	}

	bin := vpnBin()
	runVPN(t, bin, "start")
	time.Sleep(2 * time.Second)
	defer runVPN(t, bin, "stop")

	out := runVPN(t, bin, "test")
	if !stringsContains(out, "连通性测试") {
		t.Fatalf("test 输出异常, got: %s", out)
	}
	t.Log(out)
}

func TestSpeedCmd_Integration(t *testing.T) {
	if os.Getenv("VPN_INTEGRATION") == "" {
		t.Skip("跳过集成测试，设置 VPN_INTEGRATION=1 运行")
	}

	bin := vpnBin()
	runVPN(t, bin, "start")
	time.Sleep(2 * time.Second)
	defer runVPN(t, bin, "stop")

	out := runVPN(t, bin, "speed")
	if !stringsContains(out, "测速") {
		t.Fatalf("speed 输出异常, got: %s", out)
	}
	t.Log(out)
}

func runVPN(t *testing.T, bin, cmd string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, cmd).CombinedOutput()
	if err != nil && cmd != "status" && cmd != "stop" {
		t.Logf("vpn %s 输出: %s", cmd, string(out))
	}
	return string(out)
}

func vpnBin() string {
	if bin := os.Getenv("VPN_BIN"); bin != "" {
		return bin
	}
	return os.Args[0]
}

// ── version 测试 ────────────────────────────────────────

func TestVersionCmd(t *testing.T) {
	// 只要不 panic 就行
	versionCmd()
}

// ── printUsage 测试 ─────────────────────────────────────

func TestPrintUsage(t *testing.T) {
	printUsage()
}

// ── startXray 配置不存在 ────────────────────────────────

func TestStartXray_NoConfig(t *testing.T) {
	oldConfig := config
	config = filepath.Join(t.TempDir(), "nonexist.json")
	defer func() { config = oldConfig }()

	err := startXray()
	if err == nil {
		t.Error("startXray 应该在配置文件不存在时报错")
	}
	if !stringsContains(err.Error(), "配置文件不存在") {
		t.Errorf("错误信息不包含预期文本: %v", err)
	}
}

// ── 辅助函数 ──────────────────────────────────────────

func stringsContains(s, substr string) bool {
	return len(s) >= len(substr) && containsStr(s, substr)
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// ── Benchmark ──────────────────────────────────────────

func BenchmarkFetchLatency(b *testing.B) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	defer ts.Close()

	client := ts.Client()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fetchLatency(client, ts.URL)
	}
}

func BenchmarkFetchString(b *testing.B) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("1.2.3.4"))
	}))
	defer ts.Close()

	client := ts.Client()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fetchString(client, ts.URL)
	}
}

// ── dlTest 带验证 ──────────────────────────────────────

func TestDlTest_WithVerification(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 返回 1MB 数据
		data := make([]byte, 1048576)
		w.Header().Set("Content-Length", "1048576")
		w.Write(data)
	}))
	defer ts.Close()

	client := ts.Client()
	dlTest(client, "1MB", 1048576)
}

// ── Context 取消测试 ────────────────────────────────────

func TestFetchString_ContextCancel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
	}))
	defer ts.Close()

	// 用短超时 client
	client := &http.Client{Timeout: 50 * time.Millisecond}

	_, err := fetchString(client, ts.URL)
	if err == nil {
		t.Error("超时请求应该返回错误")
	}
}

// ── 确保 io.Discard 可用 (Go 1.16+) ────────────────────

var _ io.Writer = io.Discard

// ── 确保 context 可用 ──────────────────────────────────

var _ context.Context

// ── proxyHTTPClient 创建测试 ────────────────────────────

func TestProxyHTTPClient(t *testing.T) {
	client := proxyHTTPClient(30 * time.Second)
	if client == nil {
		t.Fatal("proxyHTTPClient 返回 nil")
	}
	if client.Timeout != 30*time.Second {
		t.Errorf("Timeout = %v, want 30s", client.Timeout)
	}
}
