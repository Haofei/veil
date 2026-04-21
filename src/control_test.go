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
)

func TestSendControlStatus(t *testing.T) {
	app, _, _ := newTestApplication(t)

	listener, err := net.Listen("unix", app.paths.ControlSocket)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer listener.Close()

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		var msg ControlMsg
		if err := json.NewDecoder(conn).Decode(&msg); err != nil {
			t.Errorf("decode msg: %v", err)
			return
		}

		if msg.Action != "status" {
			t.Errorf("action = %q, want status", msg.Action)
		}

		if err := json.NewEncoder(conn).Encode(ControlReply{OK: true, Status: "running (xray-core test)"}); err != nil {
			t.Errorf("encode reply: %v", err)
		}
	}()

	reply, err := app.sendControl(ControlMsg{Action: "status"})
	if err != nil {
		t.Fatalf("sendControl() error = %v", err)
	}

	if !reply.OK || reply.Status != "running (xray-core test)" {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestSendControlNotRunning(t *testing.T) {
	app, _, _ := newTestApplication(t)

	if _, err := app.sendControl(ControlMsg{Action: "status"}); err == nil {
		t.Fatal("sendControl() expected error when daemon is not running")
	}
}

func TestHandleControlConnStatus(t *testing.T) {
	app, _, _ := newTestApplication(t)
	target := writeConfigFile(t, app, "default")
	if err := os.Symlink(target, app.paths.ActiveConfig); err != nil {
		t.Fatalf("symlink active config: %v", err)
	}

	app.runtime = &fakeXrayRuntime{running: true, version: "test"}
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

	if reply.Config != "default" {
		t.Fatalf("reply.Config = %q, want default", reply.Config)
	}
	if !strings.Contains(reply.Status, "running") {
		t.Fatalf("reply.Status = %q, want running", reply.Status)
	}
}

func TestHandleControlConnSwitch(t *testing.T) {
	app, _, _ := newTestApplication(t)
	writeConfigFile(t, app, "work")
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test"}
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

	if !reply.OK || reply.Config != "work" {
		t.Fatalf("unexpected reply: %+v", reply)
	}
	if !fakeRuntime.wasStopped() {
		t.Fatal("expected runtime stop during switch")
	}
	if fakeRuntime.activeStartedConfig() != app.paths.ActiveConfig {
		t.Fatalf("startedConfig = %q, want %q", fakeRuntime.activeStartedConfig(), app.paths.ActiveConfig)
	}
}

func TestStartControlListenerStatusRoundTrip(t *testing.T) {
	app, _, _ := newTestApplication(t)
	target := writeConfigFile(t, app, "default")
	if err := os.Symlink(target, app.paths.ActiveConfig); err != nil {
		t.Fatalf("symlink active config: %v", err)
	}
	app.runtime = &fakeXrayRuntime{running: true, version: "test"}

	listener, err := app.startControlListener()
	if err != nil {
		t.Fatalf("startControlListener() error = %v", err)
	}
	defer listener.Close()

	reply, err := app.sendControl(ControlMsg{Action: "status"})
	if err != nil {
		t.Fatalf("sendControl() error = %v", err)
	}

	if !reply.OK || reply.Config != "default" {
		t.Fatalf("unexpected reply: %+v", reply)
	}
}

func TestStartControlListenerCreateDirError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	app.paths.ControlSocket = filepath.Join(blocker, "control.sock")

	if _, err := app.startControlListener(); err == nil || !strings.Contains(err.Error(), "创建控制 socket 目录失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartControlListenerRejectsNonSocketPath(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ControlSocket, []byte("x"), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	if _, err := app.startControlListener(); err == nil || !strings.Contains(err.Error(), "不是 socket") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartControlListenerRemoveOldSocketError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("socket removal permission checks are not meaningful as root")
	}

	app, _, _ := newTestApplication(t)
	listener, err := net.Listen("unix", app.paths.ControlSocket)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer listener.Close()

	socketDir := filepath.Dir(app.paths.ControlSocket)
	if err := os.Chmod(socketDir, 0500); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	defer os.Chmod(socketDir, 0700)

	if _, err := app.startControlListener(); err == nil || !strings.Contains(err.Error(), "删除旧控制 socket 失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartControlListenerLstatError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.paths.ControlSocket = filepath.Join(t.TempDir(), strings.Repeat("x", 300))

	if _, err := app.startControlListener(); err == nil || !strings.Contains(err.Error(), "检查控制 socket 失败") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHandleControlConnStop(t *testing.T) {
	app, _, _ := newTestApplication(t)
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test"}
	app.runtime = fakeRuntime
	shutdownRequested := make(chan struct{}, 1)
	app.requestShutdown = func() {
		shutdownRequested <- struct{}{}
	}

	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "stop"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}

	if !reply.OK || reply.Status != "stopping" {
		t.Fatalf("unexpected reply: %+v", reply)
	}

	select {
	case <-shutdownRequested:
	case <-time.After(time.Second):
		t.Fatal("stop handler did not request shutdown")
	}

	if fakeRuntime.wasStopped() {
		t.Fatal("runtime should be stopped by daemonMain, not the control handler")
	}
}

func TestHandleControlConnStopWithoutRequestShutdown(t *testing.T) {
	app, _, _ := newTestApplication(t)
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test"}
	app.runtime = fakeRuntime
	if err := os.WriteFile(app.paths.ControlSocket, []byte("x"), 0644); err != nil {
		t.Fatalf("write control socket placeholder: %v", err)
	}

	serverConn, clientConn := net.Pipe()
	defer clientConn.Close()

	go app.handleControlConn(serverConn)

	if err := json.NewEncoder(clientConn).Encode(ControlMsg{Action: "stop"}); err != nil {
		t.Fatalf("encode request: %v", err)
	}

	var reply ControlReply
	if err := json.NewDecoder(clientConn).Decode(&reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}

	if !reply.OK || reply.Status != "stopping" {
		t.Fatalf("unexpected reply: %+v", reply)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if fakeRuntime.wasStopped() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !fakeRuntime.wasStopped() {
		t.Fatal("runtime was not stopped")
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(app.paths.ControlSocket); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("control socket should be removed")
}

func TestHandleControlConnRestart(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if err := os.WriteFile(app.paths.ActiveConfig, []byte(`{"outbounds":[]}`), 0644); err != nil {
		t.Fatalf("write active config: %v", err)
	}
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test"}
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

	if !reply.OK {
		t.Fatalf("unexpected reply: %+v", reply)
	}
	if fakeRuntime.activeStartedConfig() != app.paths.ActiveConfig {
		t.Fatalf("startedConfig = %q, want %q", fakeRuntime.activeStartedConfig(), app.paths.ActiveConfig)
	}
}

func TestControlReachableReturnsInternalError(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.controlSender = func(ControlMsg) (ControlReply, error) {
		return ControlReply{}, errors.New("boom")
	}

	running, err := app.controlReachable()
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("unexpected error: %v", err)
	}
	if running {
		t.Fatal("running should be false on control error")
	}
}
