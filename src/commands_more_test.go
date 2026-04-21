package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func helperCommandFactory(output string) commandFactory {
	return helperCommandFactoryWithExit(output, 0)
}

func helperCommandFactoryWithExit(output string, exitCode int) commandFactory {
	return func(name string, args ...string) *exec.Cmd {
		cmdArgs := []string{"-test.run=TestCommandHelperProcess", "--", name}
		cmdArgs = append(cmdArgs, args...)
		cmd := exec.Command(os.Args[0], cmdArgs...)
		cmd.Env = append(os.Environ(),
			"GO_WANT_HELPER_PROCESS=1",
			"HELPER_STDOUT="+output,
			fmt.Sprintf("HELPER_EXIT_CODE=%d", exitCode),
		)
		return cmd
	}
}

func TestCommandHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}

	_, _ = fmt.Fprint(os.Stdout, os.Getenv("HELPER_STDOUT"))
	code := 0
	if value := os.Getenv("HELPER_EXIT_CODE"); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil {
			code = parsed
		}
	}
	os.Exit(code)
}

func writeEndpointConfig(t *testing.T, app *application, name, endpoint string) string {
	t.Helper()

	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		t.Fatalf("split endpoint: %v", err)
	}

	if err := os.MkdirAll(app.paths.ConfigDir, 0755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	path := app.configPath(name)
	content := fmt.Sprintf(`{"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"%s","port":%s}]}}]}`,
		host,
		port,
	)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	return path
}

func TestEnsureRunningStartsDaemonWhenStopped(t *testing.T) {
	app, out, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}

	running := false
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		if msg.Action != "status" {
			t.Fatalf("unexpected action: %s", msg.Action)
		}
		if !running {
			return ControlReply{}, errControlUnavailable
		}
		return ControlReply{OK: true, Status: "running (xray-core test)", Config: "default"}, nil
	}
	app.daemonLauncher = func(binaryPath, logFile string) error {
		running = true
		return nil
	}

	if err := app.ensureRunning(); err != nil {
		t.Fatalf("ensureRunning() error = %v", err)
	}

	if !strings.Contains(out.String(), "Veil 未运行，正在启动") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestStopCmdRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		if msg.Action != "stop" {
			t.Fatalf("unexpected action: %s", msg.Action)
		}
		return ControlReply{OK: true, Status: "stopping"}, nil
	}

	if err := app.stopCmd(); err != nil {
		t.Fatalf("stopCmd() error = %v", err)
	}

	if !strings.Contains(out.String(), "Veil 已停止") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestStatusCmdRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		if msg.Action != "status" {
			t.Fatalf("unexpected action: %s", msg.Action)
		}
		return ControlReply{OK: true, Status: "running (xray-core test)", Config: "default"}, nil
	}

	if err := app.statusCmd(); err != nil {
		t.Fatalf("statusCmd() error = %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "Veil 运行中") || !strings.Contains(output, "default") {
		t.Fatalf("unexpected output: %s", output)
	}
}

func TestVersionCmd(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.versionCmd()

	if !strings.Contains(out.String(), "veil 2.0.0 (xray-core test)") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestUseCmdNotRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	writeConfigFile(t, app, "work")

	if err := app.useCmd("work"); err != nil {
		t.Fatalf("useCmd() error = %v", err)
	}

	if app.activeConfigName() != "work" {
		t.Fatalf("activeConfigName() = %q, want work", app.activeConfigName())
	}
	if !strings.Contains(out.String(), "已选择 work") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestUseCmdWhileRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		switch msg.Action {
		case "status":
			return ControlReply{OK: true, Status: "running (xray-core test)", Config: "default"}, nil
		case "switch":
			return ControlReply{OK: true, Status: "running (xray-core test)", Config: msg.Config}, nil
		default:
			t.Fatalf("unexpected action: %s", msg.Action)
			return ControlReply{}, nil
		}
	}

	if err := app.useCmd("work"); err != nil {
		t.Fatalf("useCmd() error = %v", err)
	}

	if !strings.Contains(out.String(), "已切换到 work") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestLogCmdShowsTail(t *testing.T) {
	app, out, _ := newTestApplication(t)
	content := "line1\nline2\nline3\n"
	if err := os.WriteFile(app.paths.LogFile, []byte(content), 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	if err := app.logCmd(false); err != nil {
		t.Fatalf("logCmd() error = %v", err)
	}

	if !strings.Contains(out.String(), "line3") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestPingCmdPrintsResults(t *testing.T) {
	app, out, _ := newTestApplication(t)

	listenerA, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen A: %v", err)
	}
	defer listenerA.Close()
	go func() {
		conn, err := listenerA.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	listenerB, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen B: %v", err)
	}
	defer listenerB.Close()
	go func() {
		conn, err := listenerB.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()

	activeTarget := writeEndpointConfig(t, app, "alpha", listenerA.Addr().String())
	writeEndpointConfig(t, app, "beta", listenerB.Addr().String())
	if err := os.Symlink(activeTarget, app.paths.ActiveConfig); err != nil {
		t.Fatalf("symlink active config: %v", err)
	}

	if err := app.pingCmd(); err != nil {
		t.Fatalf("pingCmd() error = %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "alpha") || !strings.Contains(output, "beta") {
		t.Fatalf("unexpected output: %s", output)
	}
	if !strings.Contains(output, "* ") {
		t.Fatalf("expected active marker, got: %s", output)
	}
}

func TestDownloadTestWritesMetrics(t *testing.T) {
	app, out, _ := newTestApplication(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer server.Close()

	app.downloadURL = func(int) string { return server.URL }
	app.downloadTest(server.Client(), "local", 4096)

	if !strings.Contains(out.String(), "速度:") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestDefaultDownloadURL(t *testing.T) {
	url := defaultDownloadURL(1024)
	if !strings.Contains(url, "bytes=1024") {
		t.Fatalf("defaultDownloadURL() = %q", url)
	}
}

func TestProxyOnCmdRequiresRunning(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		return ControlReply{}, errControlUnavailable
	}

	if err := app.proxyOnCmd(); err == nil {
		t.Fatal("proxyOnCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "Veil 未运行") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestProxyOffCmd(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.commandFactory = helperCommandFactory("")

	if err := app.proxyOffCmd(); err != nil {
		t.Fatalf("proxyOffCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "系统代理已关闭") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestProxyStatusCmd(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.commandFactory = helperCommandFactory("Enabled: Yes\nServer: 127.0.0.1\nPort: 1080\n")

	if err := app.proxyStatusCmd(); err != nil {
		t.Fatalf("proxyStatusCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "系统代理: 开启") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestProxyOnCmd(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		if msg.Action != "status" {
			t.Fatalf("unexpected action: %s", msg.Action)
		}
		return ControlReply{OK: true, Status: "running (xray-core test)", Config: "default"}, nil
	}
	app.commandFactory = helperCommandFactory("")

	if err := app.proxyOnCmd(); err != nil {
		t.Fatalf("proxyOnCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "系统代理已开启") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}
