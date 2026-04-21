package main

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
)

func TestSendControlUsesCustomSender(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlSender = func(msg ControlMsg) (ControlReply, error) {
		if msg.Action != "status" {
			t.Fatalf("unexpected action: %s", msg.Action)
		}
		return ControlReply{OK: true, Status: "custom"}, nil
	}

	reply, err := app.sendControl(ControlMsg{Action: "status"})
	if err != nil {
		t.Fatalf("sendControl() error = %v", err)
	}
	if reply.Status != "custom" {
		t.Fatalf("reply.Status = %q, want custom", reply.Status)
	}
}

func TestStartControlListenerError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.paths.ControlSocket = filepath.Join(t.TempDir(), "missing", "veil.sock")

	if _, err := app.startControlListener(); err == nil {
		t.Fatal("startControlListener() expected error")
	}
}

func TestHandleControlConnStatusStopped(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.runtime = &fakeXrayRuntime{running: false}
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "status"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.Status != "stopped" {
		t.Fatalf("reply.Status = %q, want stopped", reply.Status)
	}
}

func TestHandleControlConnUnsupportedAction(t *testing.T) {
	app, _, _ := newTestApplication(t)
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "bogus"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestHandleControlConnSwitchUseConfigError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.runtime = &fakeXrayRuntime{running: true}
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "switch", Config: "missing"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestHandleControlConnSwitchStartError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	writeConfigFile(t, app, "work")
	fakeRuntime := &fakeXrayRuntime{running: true, startErr: errors.New("restart failed")}
	app.runtime = fakeRuntime
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "switch", Config: "work"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK || !strings.Contains(reply.Message, "restart failed") {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestHandleControlConnRestartError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	fakeRuntime := &fakeXrayRuntime{running: true, startErr: errors.New("restart failed")}
	app.runtime = fakeRuntime
	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "restart"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	if reply.OK || !strings.Contains(reply.Message, "restart failed") {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestDaemonMainOpenLogError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.paths.LogFile = t.TempDir()

	if code := app.daemonMain(); code != 1 {
		t.Fatalf("daemonMain() = %d, want 1", code)
	}
}

func TestDaemonMainRuntimeStartError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.runtime = &fakeXrayRuntime{startErr: errors.New("start failed")}

	if code := app.daemonMain(); code != 1 {
		t.Fatalf("daemonMain() = %d, want 1", code)
	}
}

func TestDaemonMainControlListenerError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.runtime = &fakeXrayRuntime{running: true}
	app.controlListenerStarter = func() (net.Listener, error) {
		return nil, errors.New("listen failed")
	}

	if code := app.daemonMain(); code != 1 {
		t.Fatalf("daemonMain() = %d, want 1", code)
	}
}

func TestDaemonMainSignalShutdown(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test"}
	app.runtime = fakeRuntime
	listener := &stubListener{}
	app.controlListenerStarter = func() (net.Listener, error) {
		return listener, nil
	}
	app.reconnectSignalFn = func(time.Duration, int) <-chan struct{} {
		return make(chan struct{})
	}
	app.signalNotify = func(ch chan<- os.Signal, _ ...os.Signal) {
		ch <- os.Interrupt
	}
	app.signalStop = func(chan<- os.Signal) {}

	if code := app.daemonMain(); code != 0 {
		t.Fatalf("daemonMain() = %d, want 0", code)
	}
	if !listener.closed {
		t.Fatal("listener was not closed")
	}
	if !fakeRuntime.wasStopped() {
		t.Fatal("runtime was not stopped")
	}
}

func TestDaemonMainReconnectAfterRetry(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test", startErrs: []error{nil, errors.New("retry"), nil}}
	app.runtime = fakeRuntime
	listener := &stubListener{}
	app.controlListenerStarter = func() (net.Listener, error) {
		return listener, nil
	}
	app.sleep = func(time.Duration) {}
	var signalChan chan<- os.Signal
	app.signalNotify = func(ch chan<- os.Signal, _ ...os.Signal) {
		signalChan = ch
	}
	app.signalStop = func(chan<- os.Signal) {}
	reconnectCalls := 0
	app.reconnectSignalFn = func(time.Duration, int) <-chan struct{} {
		reconnectCalls++
		ch := make(chan struct{}, 1)
		if reconnectCalls == 1 {
			ch <- struct{}{}
			return ch
		}
		go func() {
			signalChan <- os.Interrupt
		}()
		return ch
	}

	if code := app.daemonMain(); code != 0 {
		t.Fatalf("daemonMain() = %d, want 0", code)
	}
	startCalls, stopCalls := fakeRuntime.counts()
	if startCalls != 3 {
		t.Fatalf("startCalls = %d, want 3", startCalls)
	}
	if stopCalls != 3 {
		t.Fatalf("stopCalls = %d, want 3", stopCalls)
	}
}

func TestDaemonMainReconnectDoubleFailure(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test", startErrs: []error{nil, errors.New("retry-1"), errors.New("retry-2")}}
	app.runtime = fakeRuntime
	app.controlListenerStarter = func() (net.Listener, error) {
		return &stubListener{}, nil
	}
	app.sleep = func(time.Duration) {}
	app.signalNotify = func(chan<- os.Signal, ...os.Signal) {}
	app.signalStop = func(chan<- os.Signal) {}
	app.reconnectSignalFn = func(time.Duration, int) <-chan struct{} {
		ch := make(chan struct{}, 1)
		ch <- struct{}{}
		return ch
	}

	if code := app.daemonMain(); code != 1 {
		t.Fatalf("daemonMain() = %d, want 1", code)
	}
	startCalls, stopCalls := fakeRuntime.counts()
	if startCalls != 3 {
		t.Fatalf("startCalls = %d, want 3", startCalls)
	}
	if stopCalls != 2 {
		t.Fatalf("stopCalls = %d, want 2", stopCalls)
	}
}

func TestXrayRuntimeStartConfigNotFound(t *testing.T) {
	runtime := &xrayRuntime{}
	err := runtime.Start(filepath.Join(t.TempDir(), "missing.json"), filepath.Join(t.TempDir(), "veil.pid"))
	if err == nil || !strings.Contains(err.Error(), "配置文件不存在") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestXrayRuntimeStartStatError(t *testing.T) {
	runtime := &xrayRuntime{}
	err := runtime.Start(string([]byte{0}), filepath.Join(t.TempDir(), "veil.pid"))
	if err == nil || !strings.Contains(err.Error(), "读取配置失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestXrayRuntimeStartLoadError(t *testing.T) {
	lockGlobalState(t)

	runtime := &xrayRuntime{}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	oldLoad := loadXrayConfig
	oldNew := newXrayInstance
	defer func() {
		loadXrayConfig = oldLoad
		newXrayInstance = oldNew
	}()
	loadXrayConfig = func(string) (*core.Config, error) {
		return nil, errors.New("load failed")
	}
	newXrayInstance = func(*core.Config) (xrayInstance, error) {
		t.Fatal("newXrayInstance should not be called")
		return nil, nil
	}

	err := runtime.Start(configPath, filepath.Join(t.TempDir(), "veil.pid"))
	if err == nil || !strings.Contains(err.Error(), "加载配置失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestXrayRuntimeStartNewInstanceError(t *testing.T) {
	lockGlobalState(t)

	runtime := &xrayRuntime{}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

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
		return nil, errors.New("new failed")
	}

	err := runtime.Start(configPath, filepath.Join(t.TempDir(), "veil.pid"))
	if err == nil || !strings.Contains(err.Error(), "创建实例失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestXrayRuntimeStartInstanceStartError(t *testing.T) {
	lockGlobalState(t)

	runtime := &xrayRuntime{}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	instance := &stubXrayInstance{startErr: errors.New("start failed")}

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
		return instance, nil
	}

	err := runtime.Start(configPath, filepath.Join(t.TempDir(), "veil.pid"))
	if err == nil || !strings.Contains(err.Error(), "启动失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestXrayRuntimeStartPIDWriteError(t *testing.T) {
	lockGlobalState(t)

	runtime := &xrayRuntime{}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	instance := &stubXrayInstance{}

	oldLoad := loadXrayConfig
	oldNew := newXrayInstance
	oldWritePID := writePIDFile
	defer func() {
		loadXrayConfig = oldLoad
		newXrayInstance = oldNew
		writePIDFile = oldWritePID
	}()
	loadXrayConfig = func(string) (*core.Config, error) {
		return &core.Config{}, nil
	}
	newXrayInstance = func(*core.Config) (xrayInstance, error) {
		return instance, nil
	}
	writePIDFile = func(string, []byte, os.FileMode) error {
		return errors.New("write failed")
	}

	err := runtime.Start(configPath, filepath.Join(t.TempDir(), "veil.pid"))
	if err == nil || !strings.Contains(err.Error(), "写入 pid 失败") {
		t.Fatalf("unexpected error: %v", err)
	}
	if instance.closeCalls != 1 {
		t.Fatalf("closeCalls = %d, want 1", instance.closeCalls)
	}
}

func TestXrayRuntimeLifecycleSuccess(t *testing.T) {
	lockGlobalState(t)

	runtime := &xrayRuntime{}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	pidFile := filepath.Join(t.TempDir(), "veil.pid")
	instance := &stubXrayInstance{}

	oldLoad := loadXrayConfig
	oldNew := newXrayInstance
	oldWritePID := writePIDFile
	oldProcessID := processID
	defer func() {
		loadXrayConfig = oldLoad
		newXrayInstance = oldNew
		writePIDFile = oldWritePID
		processID = oldProcessID
	}()
	loadXrayConfig = func(string) (*core.Config, error) {
		return &core.Config{}, nil
	}
	newXrayInstance = func(*core.Config) (xrayInstance, error) {
		return instance, nil
	}
	processID = func() int { return 321 }

	if err := runtime.Start(configPath, pidFile); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if !runtime.IsRunning() {
		t.Fatal("runtime should be running")
	}
	pidData, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pid file: %v", err)
	}
	if string(pidData) != "321" {
		t.Fatalf("pid file = %q, want 321", string(pidData))
	}
	pidInfo, err := os.Stat(pidFile)
	if err != nil {
		t.Fatalf("stat pid file: %v", err)
	}
	if pidInfo.Mode().Perm() != 0600 {
		t.Fatalf("pid mode = %o, want 600", pidInfo.Mode().Perm())
	}
	if runtime.Version() == "" {
		t.Fatal("Version() should not be empty")
	}

	runtime.Stop(pidFile)
	if runtime.IsRunning() {
		t.Fatal("runtime should be stopped")
	}
	if instance.closeCalls != 1 {
		t.Fatalf("closeCalls = %d, want 1", instance.closeCalls)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("pid file should be removed, stat err = %v", err)
	}
}
