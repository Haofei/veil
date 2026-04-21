package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReconnectSignalTriggersAfterThreshold(t *testing.T) {
	app, _, _ := newTestApplication(t)
	app.runtime = &fakeXrayRuntime{running: false}

	ch := app.reconnectSignal(5*time.Millisecond, 2)

	select {
	case <-ch:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("reconnectSignal() did not trigger")
	}
}

func TestFollowFileStreamsAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "veil.log")
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatalf("write log: %v", err)
	}

	reader, err := os.Open(path)
	if err != nil {
		t.Fatalf("open reader: %v", err)
	}
	defer reader.Close()

	writer, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	defer writer.Close()

	var out bytes.Buffer
	done := make(chan error, 1)
	polls := 0
	sleep := func(time.Duration) {
		polls++
		switch polls {
		case 1:
			_, _ = writer.WriteString("new line\n")
		case 2:
			_ = reader.Close()
		}
	}

	go func() {
		done <- followFile(reader, &out, time.Millisecond, sleep)
	}()

	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("followFile() did not exit in time")
	}

	if !strings.Contains(out.String(), "new line") {
		t.Fatalf("unexpected output: %s", out.String())
	}
}
