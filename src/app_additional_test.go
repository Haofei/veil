package main

import (
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultDaemonLauncherSuccess(t *testing.T) {
	scriptPath := filepath.Join(t.TempDir(), "daemon.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	logFile := filepath.Join(t.TempDir(), "veil.log")

	if err := defaultDaemonLauncher(scriptPath, logFile); err != nil {
		t.Fatalf("defaultDaemonLauncher() error = %v", err)
	}
	if _, err := os.Stat(logFile); err != nil {
		t.Fatalf("stat log file: %v", err)
	}
}

func TestDefaultDaemonLauncherOpenFileError(t *testing.T) {
	logDir := t.TempDir()
	err := defaultDaemonLauncher("/bin/sh", logDir)
	if err == nil {
		t.Fatal("defaultDaemonLauncher() expected error")
	}
}

func TestDefaultDaemonLauncherStartError(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "veil.log")
	err := defaultDaemonLauncher(filepath.Join(t.TempDir(), "missing-binary"), logFile)
	if err == nil {
		t.Fatal("defaultDaemonLauncher() expected error")
	}
}

func TestLoggerReturnsConfiguredLogger(t *testing.T) {
	app, _, _ := newTestApplication(t)
	if app.logger() == nil {
		t.Fatal("logger() returned nil")
	}

	configured := log.New(os.Stdout, "veil", 0)
	app.daemonLog = configured
	if app.logger() != configured {
		t.Fatal("logger() did not return configured logger")
	}
}

func TestMainUsesDefaultApp(t *testing.T) {
	lockGlobalState(t)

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
	reconnectCh := make(chan struct{})
	app.reconnectSignalFn = func(time.Duration, int) <-chan struct{} {
		return reconnectCh
	}
	app.signalNotify = func(ch chan<- os.Signal, _ ...os.Signal) {
		ch <- os.Interrupt
	}
	app.signalStop = func(chan<- os.Signal) {}

	oldDefaultApp := defaultApp
	oldExit := mainExit
	oldArgs := os.Args
	defer func() {
		defaultApp = oldDefaultApp
		mainExit = oldExit
		os.Args = oldArgs
	}()

	defaultApp = app
	os.Args = []string{"veil", "_daemon"}
	exitCode := -1
	mainExit = func(code int) {
		exitCode = code
	}

	main()

	if exitCode != 0 {
		t.Fatalf("exitCode = %d, want 0", exitCode)
	}
	if !listener.closed {
		t.Fatal("listener was not closed")
	}
	if !fakeRuntime.wasStopped() {
		t.Fatal("runtime was not stopped")
	}
	logData, err := os.ReadFile(app.paths.LogFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	if !strings.Contains(string(logData), "Veil 已启动") {
		t.Fatalf("unexpected log data: %s", string(logData))
	}
}

func TestDefaultHomeDirFallsBackToTempDir(t *testing.T) {
	lockGlobalState(t)

	oldUserHomeDir := userHomeDir
	defer func() {
		userHomeDir = oldUserHomeDir
	}()

	userHomeDir = func() (string, error) {
		return "", errors.New("boom")
	}

	if got := defaultHomeDir(); got != os.TempDir() {
		t.Fatalf("defaultHomeDir() = %q, want %q", got, os.TempDir())
	}
}
