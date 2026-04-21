package main

import (
	"encoding/json"
	"net"
	"os"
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
	if !fakeRuntime.stopped {
		t.Fatal("expected runtime stop during switch")
	}
	if fakeRuntime.startedConfig != app.paths.ActiveConfig {
		t.Fatalf("startedConfig = %q, want %q", fakeRuntime.startedConfig, app.paths.ActiveConfig)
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

func TestHandleControlConnStop(t *testing.T) {
	app, _, _ := newTestApplication(t)
	fakeRuntime := &fakeXrayRuntime{running: true, version: "test"}
	app.runtime = fakeRuntime
	exitCalled := make(chan int, 1)
	app.exit = func(code int) {
		exitCalled <- code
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
	case code := <-exitCalled:
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(time.Second):
		t.Fatal("stop handler did not call exit")
	}

	if !fakeRuntime.stopped {
		t.Fatal("runtime was not stopped")
	}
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
	if fakeRuntime.startedConfig != app.paths.ActiveConfig {
		t.Fatalf("startedConfig = %q, want %q", fakeRuntime.startedConfig, app.paths.ActiveConfig)
	}
}
