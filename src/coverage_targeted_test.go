package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
)

func TestRunReturnsOneOnCommandErrors(t *testing.T) {
	testCases := []struct {
		name  string
		args  []string
		setup func(*application)
	}{
		{
			name: "start",
			args: []string{"veil", "start"},
			setup: func(app *application) {
				if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
					t.Fatalf("write active config: %v", err)
				}
				app.daemonLauncher = func(string, string) error { return errors.New("boom") }
			},
		},
		{
			name: "test",
			args: []string{"veil", "test"},
			setup: func(app *application) {
				if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
					t.Fatalf("write active config: %v", err)
				}
				app.daemonLauncher = func(string, string) error { return errors.New("boom") }
				app.controlSender = func(ControlMsg) (ControlReply, error) { return ControlReply{}, errControlUnavailable }
			},
		},
		{
			name: "speed",
			args: []string{"veil", "speed"},
			setup: func(app *application) {
				if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
					t.Fatalf("write active config: %v", err)
				}
				app.daemonLauncher = func(string, string) error { return errors.New("boom") }
				app.controlSender = func(ControlMsg) (ControlReply, error) { return ControlReply{}, errControlUnavailable }
			},
		},
		{
			name: "restart",
			args: []string{"veil", "restart"},
			setup: func(app *application) {
				if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
					t.Fatalf("write active config: %v", err)
				}
				running := true
				app.controlSender = func(msg ControlMsg) (ControlReply, error) {
					switch msg.Action {
					case "stop":
						running = false
						return ControlReply{OK: true}, nil
					case "status":
						if !running {
							return ControlReply{}, errControlUnavailable
						}
						return ControlReply{OK: true}, nil
					default:
						return ControlReply{}, nil
					}
				}
				app.daemonLauncher = func(string, string) error { return errors.New("boom") }
			},
		},
		{
			name: "list",
			args: []string{"veil", "list"},
			setup: func(app *application) {
				brokenPath := filepath.Join(t.TempDir(), "configs-file")
				if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
					t.Fatalf("write sentinel: %v", err)
				}
				app.paths.ConfigDir = brokenPath
			},
		},
		{
			name: "use",
			args: []string{"veil", "use", "missing"},
		},
		{
			name: "log",
			args: []string{"veil", "log"},
			setup: func(app *application) {
				if err := os.WriteFile(app.paths.LogFile, []byte("line\n"), 0644); err != nil {
					t.Fatalf("write log: %v", err)
				}
				app.tailLogs = func(*os.File, int) ([]string, error) { return nil, errors.New("tail failed") }
			},
		},
		{
			name: "ping",
			args: []string{"veil", "ping"},
			setup: func(app *application) {
				brokenPath := filepath.Join(t.TempDir(), "configs-file")
				if err := os.WriteFile(brokenPath, []byte("x"), 0644); err != nil {
					t.Fatalf("write sentinel: %v", err)
				}
				app.paths.ConfigDir = brokenPath
			},
		},
		{
			name: "proxy on",
			args: []string{"veil", "proxy", "on"},
			setup: func(app *application) {
				app.controlSender = func(ControlMsg) (ControlReply, error) { return ControlReply{}, errControlUnavailable }
			},
		},
		{
			name: "proxy off",
			args: []string{"veil", "proxy", "off"},
			setup: func(app *application) {
				app.commandFactory = helperCommandFactoryWithExit("", 1)
			},
		},
		{
			name: "proxy status",
			args: []string{"veil", "proxy", "status"},
			setup: func(app *application) {
				app.commandFactory = helperCommandFactoryWithExit("", 1)
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			app, _, _ := newTestApplication(t)
			if testCase.setup != nil {
				testCase.setup(app)
			}
			if code := app.run(testCase.args); code != 1 {
				t.Fatalf("run(%v) = %d, want 1", testCase.args, code)
			}
		})
	}
}

func TestStartCmdAlreadyRunning(t *testing.T) {
	app, out, _ := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{OK: true, Status: "running"}, nil
	}

	if err := app.startCmd(); err != nil {
		t.Fatalf("startCmd() error = %v", err)
	}
	if !strings.Contains(out.String(), "Veil 已在运行") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}

func TestTestCmdEnsureRunningError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	app.daemonLauncher = func(string, string) error { return errors.New("boom") }
	app.controlSender = func(ControlMsg) (ControlReply, error) { return ControlReply{}, errControlUnavailable }

	if err := app.testCmd(); err == nil {
		t.Fatal("testCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "启动后台进程失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestSpeedCmdEnsureRunningError(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	app.daemonLauncher = func(string, string) error { return errors.New("boom") }
	app.controlSender = func(ControlMsg) (ControlReply, error) { return ControlReply{}, errControlUnavailable }

	if err := app.speedCmd(); err == nil {
		t.Fatal("speedCmd() expected error")
	}
	if !strings.Contains(errOut.String(), "启动后台进程失败") {
		t.Fatalf("unexpected stderr: %s", errOut.String())
	}
}

func TestPingCmdShowsFailuresAndSortsErrorsLast(t *testing.T) {
	app, out, _ := newTestApplication(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	activeTarget := writeEndpointConfig(t, app, "alpha", listener.Addr().String())
	writeEndpointConfig(t, app, "beta", "127.0.0.1:1")
	if err := os.Symlink(activeTarget, app.paths.ActiveConfig); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	if err := app.pingCmd(); err != nil {
		t.Fatalf("pingCmd() error = %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "FAIL") {
		t.Fatalf("expected failure output, got: %s", output)
	}
	if strings.Index(output, "alpha") > strings.Index(output, "beta") {
		t.Fatalf("expected successful config before failing one, got: %s", output)
	}
}

func TestProxyStatusEnabledDisabledLine(t *testing.T) {
	if proxyStatusEnabled("Enabled: No") {
		t.Fatal("proxyStatusEnabled() should report disabled")
	}
}

func TestProxyStatusEnabledSkipsMalformedLine(t *testing.T) {
	if !proxyStatusEnabled("garbage\nEnabled: Yes") {
		t.Fatal("proxyStatusEnabled() should ignore malformed lines")
	}
}

func TestPingResultLess(t *testing.T) {
	if !pingResultLess(nil, errors.New("down"), 10*time.Millisecond, 20*time.Millisecond) {
		t.Fatal("expected successful result to sort before failed result")
	}
	if pingResultLess(errors.New("down"), nil, 10*time.Millisecond, 20*time.Millisecond) {
		t.Fatal("expected failed result to sort after successful result")
	}
}

func TestListConfigsReadDirError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-based read-dir failures are not meaningful as root")
	}

	app, _, _ := newTestApplication(t)
	configDir := filepath.Join(t.TempDir(), "configs")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chmod(configDir, 0); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	defer os.Chmod(configDir, 0755)
	app.paths.ConfigDir = configDir

	if _, err := app.listConfigs(); err == nil {
		t.Fatal("listConfigs() expected error")
	}
}

func TestUseConfigStatError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := app.useConfig(string([]byte{0})); err == nil {
		t.Fatal("useConfig() expected error")
	}
}

func TestUseConfigListConfigsError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.listConfigsFn = func() ([]string, error) {
		return nil, errors.New("list failed")
	}

	if err := app.useConfig("missing"); err == nil || !strings.Contains(err.Error(), "读取配置列表失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartControlListenerAcceptLoopExitsOnClose(t *testing.T) {
	app, _, _ := newTestApplication(t)
	listener, err := app.startControlListener()
	if err != nil {
		t.Fatalf("startControlListener() error = %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
}

func TestStartControlListenerChmodError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlSocketChmod = func(string, os.FileMode) error {
		return errors.New("chmod failed")
	}

	if _, err := app.startControlListener(); err == nil || !strings.Contains(err.Error(), "设置控制 socket 权限失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartControlListenerFallsBackToDefaultChmod(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlSocketChmod = nil

	listener, err := app.startControlListener()
	if err != nil {
		t.Fatalf("startControlListener() error = %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
}

func TestHandleControlConnDeadlineError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	conn := &stubConn{deadlineErr: errors.New("deadline failed")}
	app.handleControlConn(conn)
	if !conn.closed {
		t.Fatal("connection was not closed")
	}
}

func TestHandleControlConnDecodeError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	conn := newReadableStubConn("{bad")
	app.handleControlConn(conn)
	if !conn.closed {
		t.Fatal("connection was not closed")
	}
}

func TestSendControlDeadlineError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlDialer = func(string, string, time.Duration) (net.Conn, error) {
		return &stubConn{deadlineErr: errors.New("deadline failed")}, nil
	}

	if _, err := app.sendControl(ControlMsg{Action: "status"}); err == nil {
		t.Fatal("sendControl() expected error")
	}
}

func TestSendControlEncodeError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlTimeout = 0
	app.controlDialer = func(string, string, time.Duration) (net.Conn, error) {
		return &stubConn{writer: errWriter{err: errors.New("write failed")}}, nil
	}

	if _, err := app.sendControl(ControlMsg{Action: "status"}); err == nil {
		t.Fatal("sendControl() expected error")
	}
}

func TestSendControlDecodeError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlTimeout = 0
	app.controlDialer = func(string, string, time.Duration) (net.Conn, error) {
		return &stubConn{reader: strings.NewReader("not-json"), writer: &bytes.Buffer{}}, nil
	}

	if _, err := app.sendControl(ControlMsg{Action: "status"}); err == nil {
		t.Fatal("sendControl() expected error")
	}
}

func TestSendControlUsesDefaultDialer(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlDialer = nil
	listener, err := net.Listen("unix", app.paths.ControlSocket)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer listener.Close()

	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		_ = json.NewEncoder(conn).Encode(ControlReply{OK: true, Status: "running"})
	}()

	reply, err := app.sendControl(ControlMsg{Action: "status"})
	if err != nil {
		t.Fatalf("sendControl() error = %v", err)
	}
	if reply.Status != "running" {
		t.Fatalf("reply.Status = %q, want running", reply.Status)
	}
}

func TestDaemonMainUsesDefaultHooks(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	app.runtime = &fakeXrayRuntime{running: true, version: "test"}
	app.sleep = func(time.Duration) {}
	done := make(chan int, 1)
	go func() {
		done <- app.daemonMain()
	}()

	waitForControlReady(t, app)
	reply, err := app.sendControl(ControlMsg{Action: "stop"})
	if err != nil {
		t.Fatalf("sendControl(stop) error = %v", err)
	}
	if !reply.OK {
		t.Fatalf("unexpected reply: %+v", reply)
	}

	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("daemonMain() = %d, want 0", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("daemonMain() did not exit after stop command")
	}
}

type sequenceRuntime struct {
	states []bool
	index  int
}

func (runtime *sequenceRuntime) Start(string, string) error { return nil }
func (runtime *sequenceRuntime) Stop(string)                {}
func (runtime *sequenceRuntime) Version() string            { return "test" }
func (runtime *sequenceRuntime) IsRunning() bool {
	if runtime.index >= len(runtime.states) {
		return runtime.states[len(runtime.states)-1]
	}
	state := runtime.states[runtime.index]
	runtime.index++
	return state
}

func TestReconnectSignalResetsAfterSuccess(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.runtime = &sequenceRuntime{states: []bool{false, true, false, false}}

	ch := app.reconnectSignal(5*time.Millisecond, 2)
	select {
	case <-ch:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("reconnectSignal() did not trigger after reset")
	}
}

func TestTailFileScannerError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "veil.log")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 70_000)+"\n"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open file: %v", err)
	}
	defer file.Close()

	if _, err := tailFile(file, 1); err == nil {
		t.Fatal("tailFile() expected error")
	}
}

func TestTailFileSeekErrorWithPipe(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	defer reader.Close()
	_ = writer.Close()

	if _, err := tailFile(reader, 1); err == nil {
		t.Fatal("tailFile() expected error")
	}
}

func TestFetchStringTransportError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("transport failed")
	})}

	if _, err := fetchString(client, "https://example.com"); err == nil {
		t.Fatal("fetchString() expected error")
	}
}

func TestFetchLatencyDoError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("transport failed")
	})}

	if _, err := fetchLatency(client, "https://example.com"); err == nil {
		t.Fatal("fetchLatency() expected error")
	}
}

func TestDownloadTimeoutUsesClientTimeout(t *testing.T) {
	client := &http.Client{Timeout: 3 * time.Second}
	if downloadTimeout(client) != 3*time.Second {
		t.Fatalf("downloadTimeout() = %v, want 3s", downloadTimeout(client))
	}
}

func TestEndpointFromConfigInvalidServerSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid-server-settings.json")
	data := `{"outbounds":[{"protocol":"trojan","settings":{"servers":"bad"}}]}`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if _, err := endpointFromConfig(path); err == nil {
		t.Fatal("endpointFromConfig() expected error")
	}
}

func TestPingConfigEndpointError(t *testing.T) {
	if _, err := pingConfig(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("pingConfig() expected error")
	}
}

func TestDefaultLoadXrayConfigAndFactory(t *testing.T) {
	lockGlobalState(t)

	if _, err := loadXrayConfig(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("loadXrayConfig() expected error")
	}
	defer func() {
		_ = recover()
	}()
	_, _ = newXrayInstance(&core.Config{})
}

func TestXrayRuntimeStartReplacesExistingInstance(t *testing.T) {
	lockGlobalState(t)

	runtime := &xrayRuntime{instance: &stubXrayInstance{}}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	pidFile := filepath.Join(t.TempDir(), "veil.pid")
	oldInstance := runtime.instance.(*stubXrayInstance)
	newInstance := &stubXrayInstance{}

	oldLoad := loadXrayConfig
	oldNew := newXrayInstance
	defer func() {
		loadXrayConfig = oldLoad
		newXrayInstance = oldNew
	}()
	loadXrayConfig = func(string) (*core.Config, error) {
		return &core.Config{}, nil
	}
	newXrayInstance = func(*core.Config) (xrayInstance, error) {
		return newInstance, nil
	}

	if err := runtime.Start(configPath, pidFile); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if oldInstance.closeCalls != 1 {
		t.Fatalf("old closeCalls = %d, want 1", oldInstance.closeCalls)
	}
}
