package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeXrayRuntime struct {
	mu            sync.Mutex
	running       bool
	version       string
	startErr      error
	startErrs     []error
	startedConfig string
	stopped       bool
	startCalls    int
	stopCalls     int
}

func (f *fakeXrayRuntime) Start(configPath, pidFile string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.startCalls++
	if len(f.startErrs) > 0 {
		err := f.startErrs[0]
		f.startErrs = f.startErrs[1:]
		if err != nil {
			return err
		}
	} else if f.startErr != nil {
		return f.startErr
	}
	f.startedConfig = configPath
	f.running = true
	return nil
}

func (f *fakeXrayRuntime) Stop(pidFile string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.running = false
	f.stopped = true
	f.stopCalls++
}

func (f *fakeXrayRuntime) IsRunning() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.running
}

func (f *fakeXrayRuntime) Version() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.version != "" {
		return f.version
	}
	return "test"
}

func (f *fakeXrayRuntime) wasStopped() bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.stopped
}

func (f *fakeXrayRuntime) activeStartedConfig() string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.startedConfig
}

func (f *fakeXrayRuntime) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.startCalls, f.stopCalls
}

func newTestApplication(t *testing.T) (*application, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()

	homeDir := t.TempDir()
	socketDir, err := os.MkdirTemp("", "veil-sock-")
	if err != nil {
		t.Fatalf("create socket dir: %v", err)
	}
	controlSocket := filepath.Join(socketDir, "control.sock")
	app := newApplication(newAppPaths(homeDir, controlSocket))
	if err := os.MkdirAll(app.paths.VeilDir, 0755); err != nil {
		t.Fatalf("create veil dir: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Remove(controlSocket)
		_ = os.RemoveAll(socketDir)
	})
	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}

	app.out = out
	app.errOut = errOut
	app.sleep = func(time.Duration) {}
	app.runtime = &fakeXrayRuntime{version: "test"}
	app.daemonLauncher = func(binaryPath, logFile string) error { return nil }
	app.binaryPath = "veil"

	return app, out, errOut
}

func writeConfigFile(t *testing.T, app *application, name string) string {
	t.Helper()

	if err := os.MkdirAll(app.paths.ConfigDir, 0755); err != nil {
		t.Fatalf("创建配置目录失败: %v", err)
	}

	path := app.configPath(name)
	if err := os.WriteFile(path, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}

	return path
}

func TestRunWithoutArgsPrintsUsage(t *testing.T) {
	app, out, _ := newTestApplication(t)

	code := app.run([]string{"veil"})
	if code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}

	if !strings.Contains(out.String(), "用法: veil") {
		t.Fatalf("usage output missing: %s", out.String())
	}
}

func TestRunUseWithoutNameShowsList(t *testing.T) {
	app, out, errOut := newTestApplication(t)
	writeConfigFile(t, app, "default")

	code := app.run([]string{"veil", "use"})
	if code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}

	if !strings.Contains(errOut.String(), "用法: veil use <配置名>") {
		t.Fatalf("expected use usage, got: %s", errOut.String())
	}

	if !strings.Contains(out.String(), "default") {
		t.Fatalf("expected config list, got: %s", out.String())
	}
}

func TestStartCmdWithoutActiveConfigShowsAvailableConfigs(t *testing.T) {
	app, _, errOut := newTestApplication(t)
	writeConfigFile(t, app, "default")

	err := app.startCmd()
	if err == nil {
		t.Fatal("startCmd() expected error when active config is missing")
	}

	output := errOut.String()
	if !strings.Contains(output, "错误: 未激活配置") {
		t.Fatalf("expected missing active config message, got: %s", output)
	}
	if !strings.Contains(output, "default") {
		t.Fatalf("expected available config names, got: %s", output)
	}
}

func TestStartCmdLaunchesDaemonAndPrintsStatus(t *testing.T) {
	app, out, errOut := newTestApplication(t)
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

	launched := false
	app.daemonLauncher = func(binaryPath, logFile string) error {
		launched = true
		running = true
		return nil
	}

	if err := app.startCmd(); err != nil {
		t.Fatalf("startCmd() error = %v", err)
	}

	if !launched {
		t.Fatal("daemon launcher was not called")
	}

	if !strings.Contains(out.String(), "Veil 已启动") {
		t.Fatalf("expected start output, got: %s", out.String())
	}

	if errOut.Len() != 0 {
		t.Fatalf("unexpected stderr output: %s", errOut.String())
	}
}

func TestListCmdMarksActiveConfig(t *testing.T) {
	app, out, _ := newTestApplication(t)
	writeConfigFile(t, app, "alpha")
	betaPath := writeConfigFile(t, app, "beta")

	if err := os.Symlink(betaPath, app.paths.ActiveConfig); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	if err := app.listCmd(); err != nil {
		t.Fatalf("listCmd() error = %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "* beta") {
		t.Fatalf("expected active marker, got: %s", output)
	}
}
