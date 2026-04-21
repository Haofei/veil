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

func newRunnableApp(t *testing.T) (*application, *strings.Builder, *strings.Builder, *bool) {
	t.Helper()

	app, outBuffer, errBuffer := newTestApplication(t)
	out := &strings.Builder{}
	errOut := &strings.Builder{}
	out.WriteString(outBuffer.String())
	errOut.WriteString(errBuffer.String())
	app.out = out
	app.errOut = errOut

	listenerA, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen A: %v", err)
	}
	t.Cleanup(func() { _ = listenerA.Close() })
	go func() {
		for {
			conn, acceptErr := listenerA.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	listenerB, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen B: %v", err)
	}
	t.Cleanup(func() { _ = listenerB.Close() })
	go func() {
		for {
			conn, acceptErr := listenerB.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	activeTarget := writeEndpointConfig(t, app, "alpha", listenerA.Addr().String())
	writeEndpointConfig(t, app, "beta", listenerB.Addr().String())
	if err := os.Symlink(activeTarget, app.paths.ActiveConfig); err != nil {
		t.Fatalf("create active symlink: %v", err)
	}
	if err := os.WriteFile(app.paths.LogFile, []byte("line1\nline2\n"), 0644); err != nil {
		t.Fatalf("write log file: %v", err)
	}

	running := true
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		switch msg.Action {
		case "status":
			if !running {
				return ControlReply{}, errControlUnavailable
			}
			return ControlReply{OK: true, Status: "running (xray-core test)", Config: app.activeConfigName()}, nil
		case "stop":
			running = false
			return ControlReply{OK: true, Status: "stopping"}, nil
		case "switch":
			return ControlReply{OK: true, Status: "running (xray-core test)", Config: msg.Config}, nil
		default:
			return ControlReply{}, nil
		}
	}
	app.daemonLauncher = func(binaryPath, logFile string) error {
		running = true
		return nil
	}
	app.commandFactory = helperCommandFactory("Enabled: Yes\nServer: 127.0.0.1\nPort: 1080\n")
	app.proxyClient = func(proxy string, timeout time.Duration) *http.Client {
		return &http.Client{Timeout: timeout}
	}
	app.fetchStringFn = func(*http.Client, string) (string, error) {
		return "1.2.3.4", nil
	}
	app.fetchStatusFn = func(*http.Client, string) (int, error) {
		return http.StatusOK, nil
	}
	latencies := []time.Duration{10 * time.Millisecond, 12 * time.Millisecond, 14 * time.Millisecond, 16 * time.Millisecond, 18 * time.Millisecond}
	latencyIndex := 0
	app.fetchLatencyFn = func(*http.Client, string) (time.Duration, error) {
		if latencyIndex >= len(latencies) {
			return latencies[len(latencies)-1], nil
		}
		latency := latencies[latencyIndex]
		latencyIndex++
		return latency, nil
	}
	app.downloadRunner = func(*http.Client, string) (downloadMetrics, error) {
		return downloadMetrics{WrittenBytes: 1024 * 1024, Elapsed: time.Second}, nil
	}
	app.followLogs = func(*os.File, io.Writer, time.Duration, func(time.Duration)) error {
		return nil
	}

	return app, out, errOut, &running
}

func TestRunDispatchesCommands(t *testing.T) {
	testCases := []struct {
		name       string
		args       []string
		setup      func(*application, *bool)
		wantCode   int
		wantOutput string
		wantErr    string
	}{
		{
			name:       "start",
			args:       []string{"veil", "start"},
			setup:      func(_ *application, running *bool) { *running = false },
			wantCode:   0,
			wantOutput: "Veil 已启动",
		},
		{
			name:       "stop",
			args:       []string{"veil", "stop"},
			wantCode:   0,
			wantOutput: "Veil 已停止",
		},
		{
			name:       "status",
			args:       []string{"veil", "status"},
			wantCode:   0,
			wantOutput: "Veil 运行中",
		},
		{
			name:       "test",
			args:       []string{"veil", "test"},
			wantCode:   0,
			wantOutput: "出口 IP: 1.2.3.4",
		},
		{
			name:       "speed",
			args:       []string{"veil", "speed"},
			wantCode:   0,
			wantOutput: "平均延迟:",
		},
		{
			name:       "restart",
			args:       []string{"veil", "restart"},
			wantCode:   0,
			wantOutput: "Veil 已启动",
		},
		{
			name:       "version",
			args:       []string{"veil", "version"},
			wantCode:   0,
			wantOutput: "veil 2.0.0",
		},
		{
			name:       "list",
			args:       []string{"veil", "list"},
			wantCode:   0,
			wantOutput: "可用配置:",
		},
		{
			name:       "use",
			args:       []string{"veil", "use", "beta"},
			setup:      func(_ *application, running *bool) { *running = false },
			wantCode:   0,
			wantOutput: "已选择 beta",
		},
		{
			name:       "log",
			args:       []string{"veil", "log"},
			wantCode:   0,
			wantOutput: "line2",
		},
		{
			name:       "log follow",
			args:       []string{"veil", "log", "-f"},
			wantCode:   0,
			wantOutput: "line2",
		},
		{
			name:       "ping",
			args:       []string{"veil", "ping"},
			wantCode:   0,
			wantOutput: "节点延迟排行",
		},
		{
			name:       "proxy on",
			args:       []string{"veil", "proxy", "on"},
			wantCode:   0,
			wantOutput: "系统代理已开启",
		},
		{
			name:       "proxy off",
			args:       []string{"veil", "proxy", "off"},
			wantCode:   0,
			wantOutput: "系统代理已关闭",
		},
		{
			name:       "proxy status",
			args:       []string{"veil", "proxy", "status"},
			wantCode:   0,
			wantOutput: "系统代理: 开启",
		},
		{
			name:     "proxy missing argument",
			args:     []string{"veil", "proxy"},
			wantCode: 1,
			wantErr:  "用法: veil proxy {on|off|status}",
		},
		{
			name:     "proxy invalid argument",
			args:     []string{"veil", "proxy", "bad"},
			wantCode: 1,
			wantErr:  "用法: veil proxy {on|off|status}",
		},
		{
			name:       "unknown command",
			args:       []string{"veil", "bogus"},
			wantCode:   1,
			wantOutput: "用法: veil",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			app, out, errOut, running := newRunnableApp(t)
			if testCase.setup != nil {
				testCase.setup(app, running)
			}

			code := app.run(testCase.args)
			if code != testCase.wantCode {
				t.Fatalf("run(%v) = %d, want %d", testCase.args, code, testCase.wantCode)
			}
			if testCase.wantOutput != "" && !strings.Contains(out.String(), testCase.wantOutput) {
				t.Fatalf("stdout = %q, want substring %q", out.String(), testCase.wantOutput)
			}
			if testCase.wantErr != "" && !strings.Contains(errOut.String(), testCase.wantErr) {
				t.Fatalf("stderr = %q, want substring %q", errOut.String(), testCase.wantErr)
			}
		})
	}
}

func TestEnsureRunningWhenAlreadyRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running", Config: "default"}, nil
	}

	if err := app.ensureRunning(); err != nil {
		t.Fatalf("ensureRunning() error = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("expected no output, got %q", out.String())
	}
}

func TestEnsureRunningReturnsStartError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{}, errControlUnavailable
	}
	app.daemonLauncher = func(binaryPath, logFile string) error {
		return errors.New("boom")
	}
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}

	if err := app.ensureRunning(); err == nil {
		t.Fatal("ensureRunning() expected error")
	}
	if !strings.Contains(errOut.String(), "启动后台进程失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestEnsureRunningReturnsStatusError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("status failed")
	}

	if err := app.ensureRunning(); err == nil || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartCmdWithoutConfigs(t *testing.T) {
	app, _, errOut := newTestApplication(t)

	err := app.startCmd()
	if err == nil {
		t.Fatal("startCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "错误: 没有配置文件") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStartCmdStatusCheckError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("status failed")
	}

	err := app.startCmd()
	if err == nil || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "检查运行状态失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStartCmdListConfigsError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	brokenPath := filepath.Join(t.TempDir(), "configs-file")
	if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	app.paths.ConfigDir = brokenPath

	err := app.startCmd()
	if err == nil {
		t.Fatal("startCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "读取配置失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStartCmdStatError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.paths.ActiveConfig = string([]byte{0})

	err := app.startCmd()
	if err == nil {
		t.Fatal("startCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "读取配置失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStartCmdRunDaemonError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	app.daemonLauncher = func(binaryPath, logFile string) error {
		return errors.New("launch failed")
	}

	err := app.startCmd()
	if err == nil {
		t.Fatal("startCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "启动后台进程失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStartCmdDaemonHealthCheckFailure(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{}, errControlUnavailable
	}

	err := app.startCmd()
	if err == nil {
		t.Fatal("startCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "启动失败，查看日志") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStopCmdWhenNotRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{}, errControlUnavailable
	}

	if err := app.stopCmd(); err != nil {
		t.Fatalf("stopCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "Veil 未运行") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestStatusCmdWhenNotRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{}, errControlUnavailable
	}

	if err := app.statusCmd(); err != nil {
		t.Fatalf("statusCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "Veil 未运行") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestStopCmdReturnsInternalError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("stop failed")
	}

	err := app.stopCmd()
	if err == nil || !strings.Contains(err.Error(), "stop failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "停止失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStopCmdRejectedWithoutMessage(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{OK: false}, nil
	}

	err := app.stopCmd()
	if err == nil || !strings.Contains(err.Error(), "停止失败") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "停止失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStopCmdRejectedWithMessage(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{OK: false, Message: "denied"}, nil
	}

	err := app.stopCmd()
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "denied") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestStatusCmdReturnsInternalError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("status failed")
	}

	err := app.statusCmd()
	if err == nil || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "读取状态失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestTestCmdIPFailure(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}
	app.proxyClient = func(string, time.Duration) *http.Client { return &http.Client{} }
	app.fetchStringFn = func(*http.Client, string) (string, error) { return "", errors.New("ip failed") }

	err := app.testCmd()
	if err == nil {
		t.Fatal("testCmd() expected error")
	}
	if !strings.Contains(out.String(), "获取 IP 失败") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestTestCmdGoogleAndLatencyFailures(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}
	app.proxyClient = func(string, time.Duration) *http.Client { return &http.Client{} }
	app.fetchStringFn = func(*http.Client, string) (string, error) { return "1.2.3.4", nil }
	app.fetchStatusFn = func(*http.Client, string) (int, error) { return 0, errors.New("google failed") }
	app.fetchLatencyFn = func(*http.Client, string) (time.Duration, error) { return 0, errors.New("slow") }

	if err := app.testCmd(); err == nil {
		t.Fatal("testCmd() expected error")
	}
	if !strings.Contains(out.String(), "Google: FAIL") || !strings.Contains(out.String(), "apple.com: 超时") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestTestCmdGoogleStatusFailure(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}
	app.proxyClient = func(string, time.Duration) *http.Client { return &http.Client{} }
	app.fetchStringFn = func(*http.Client, string) (string, error) { return "1.2.3.4", nil }
	app.fetchStatusFn = func(*http.Client, string) (int, error) { return http.StatusBadGateway, nil }
	app.fetchLatencyFn = func(*http.Client, string) (time.Duration, error) { return 5 * time.Millisecond, nil }

	if err := app.testCmd(); err == nil {
		t.Fatal("testCmd() expected error")
	}
	if !strings.Contains(out.String(), "Google: FAIL (502)") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestTestCmdLatencyFailureOnly(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}
	app.proxyClient = func(string, time.Duration) *http.Client { return &http.Client{} }
	app.fetchStringFn = func(*http.Client, string) (string, error) { return "1.2.3.4", nil }
	app.fetchStatusFn = func(*http.Client, string) (int, error) { return http.StatusOK, nil }
	app.fetchLatencyFn = func(*http.Client, string) (time.Duration, error) { return 0, errors.New("slow") }

	err := app.testCmd()
	if err == nil || !strings.Contains(err.Error(), "slow") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "apple.com: 超时") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestSpeedCmdNoLatencySamples(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}
	app.proxyClient = func(string, time.Duration) *http.Client { return &http.Client{} }
	app.fetchLatencyFn = func(*http.Client, string) (time.Duration, error) {
		return 0, errors.New("timeout")
	}
	app.downloadRunner = func(*http.Client, string) (downloadMetrics, error) {
		return downloadMetrics{WrittenBytes: 1024, Elapsed: time.Second}, nil
	}

	if err := app.speedCmd(); err != nil {
		t.Fatalf("speedCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "平均: N/A") || !strings.Contains(out.String(), "平均延迟: N/A") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestDownloadTestFailure(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.downloadRunner = func(*http.Client, string) (downloadMetrics, error) {
		return downloadMetrics{}, errors.New("download failed")
	}

	app.downloadTest(&http.Client{}, "broken", 1)
	if !strings.Contains(out.String(), "测试失败") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestListCmdNoConfigs(t *testing.T) {
	app, out, _ := newTestApplication(t)

	if err := app.listCmd(); err != nil {
		t.Fatalf("listCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "没有配置文件") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestListCmdError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	brokenPath := filepath.Join(t.TempDir(), "configs-file")
	if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	app.paths.ConfigDir = brokenPath

	err := app.listCmd()
	if err == nil {
		t.Fatal("listCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "读取配置失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestUseCmdSwitchError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		switch msg.Action {
		case "status":
			return ControlReply{OK: true, Status: "running"}, nil
		case "switch":
			return ControlReply{}, errors.New("switch failed")
		default:
			return ControlReply{}, nil
		}
	}

	err := app.useCmd("work")
	if err == nil {
		t.Fatal("useCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "切换失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestUseCmdRejectedSwitch(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		switch msg.Action {
		case "status":
			return ControlReply{OK: true, Status: "running"}, nil
		case "switch":
			return ControlReply{OK: false, Message: "denied"}, nil
		default:
			return ControlReply{}, nil
		}
	}

	err := app.useCmd("work")
	if err == nil {
		t.Fatal("useCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "denied") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestUseCmdMissingConfig(t *testing.T) {
	app, _, errOut := newTestApplication(t)

	err := app.useCmd("missing")
	if err == nil {
		t.Fatal("useCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "错误:") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestUseCmdStatusCheckError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("status failed")
	}

	err := app.useCmd("work")
	if err == nil || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "检查运行状态失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestLogCmdMissingFile(t *testing.T) {
	app, out, _ := newTestApplication(t)

	if err := app.logCmd(false); err != nil {
		t.Fatalf("logCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "日志文件不存在") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestLogCmdTailError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	if err := os.WriteFile(app.paths.LogFile, []byte("line\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	app.tailLogs = func(*os.File, int) ([]string, error) {
		return nil, errors.New("tail failed")
	}

	err := app.logCmd(false)
	if err == nil {
		t.Fatal("logCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "读取日志失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestLogCmdFollowUsesFollower(t *testing.T) {
	app, out, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.LogFile, []byte("line\n"), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	app.followLogs = func(*os.File, io.Writer, time.Duration, func(time.Duration)) error {
		fmt.Fprintln(out, "followed")
		return nil
	}

	if err := app.logCmd(true); err != nil {
		t.Fatalf("logCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "followed") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestPingCmdNoConfigs(t *testing.T) {
	app, out, _ := newTestApplication(t)

	if err := app.pingCmd(); err != nil {
		t.Fatalf("pingCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "没有配置文件") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestPingCmdListError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	brokenPath := filepath.Join(t.TempDir(), "configs-file")
	if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
		t.Fatalf("write sentinel file: %v", err)
	}
	app.paths.ConfigDir = brokenPath

	err := app.pingCmd()
	if err == nil {
		t.Fatal("pingCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "读取配置失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestProxyOnCmdCommandFailure(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}
	app.commandFactory = helperCommandFactoryWithExit("", 1)

	err := app.proxyOnCmd()
	if err == nil {
		t.Fatal("proxyOnCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "设置系统代理失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestProxyOnCmdStatusCheckError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("status failed")
	}

	err := app.proxyOnCmd()
	if err == nil || !strings.Contains(err.Error(), "status failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(errOut.String(), "检查运行状态失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestProxyOffCmdCommandFailure(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.commandFactory = helperCommandFactoryWithExit("", 1)

	err := app.proxyOffCmd()
	if err == nil {
		t.Fatal("proxyOffCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "关闭系统代理失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestProxyStatusCmdDisabled(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.commandFactory = helperCommandFactory("Enabled: No\nServer: 127.0.0.1\nPort: 1080\n")

	if err := app.proxyStatusCmd(); err != nil {
		t.Fatalf("proxyStatusCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "系统代理: 关闭") {
		t.Fatalf("unexpected stdout: %s", out.String())
	}
}

func TestProxyStatusCmdError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.commandFactory = helperCommandFactoryWithExit("", 1)

	err := app.proxyStatusCmd()
	if err == nil {
		t.Fatal("proxyStatusCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "读取系统代理状态失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestProxyStatusEnabled(t *testing.T) {
	if !proxyStatusEnabled("Enabled: On") {
		t.Fatal("proxyStatusEnabled() should detect enabled state")
	}
	if proxyStatusEnabled("Server: 127.0.0.1") {
		t.Fatal("proxyStatusEnabled() should report disabled when Enabled line is missing")
	}
}
