package main

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

var globalStateMu sync.Mutex

func lockGlobalState(t *testing.T) {
	t.Helper()
	globalStateMu.Lock()
	t.Cleanup(globalStateMu.Unlock)
}

func waitForControlReady(t *testing.T, app *application) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := app.sendControl(ControlMsg{Action: "status"}); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("control socket did not become ready")
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

type errReadCloser struct {
	err error
}

func (reader errReadCloser) Read([]byte) (int, error) {
	return 0, reader.err
}

func (reader errReadCloser) Close() error {
	return nil
}

type stubListener struct {
	closed bool
}

func (listener *stubListener) Accept() (net.Conn, error) {
	return nil, errors.New("accept not implemented")
}

func (listener *stubListener) Close() error {
	listener.closed = true
	return nil
}

func (listener *stubListener) Addr() net.Addr {
	return stubAddr("stub")
}

type stubAddr string

func (address stubAddr) Network() string {
	return string(address)
}

func (address stubAddr) String() string {
	return string(address)
}

type stubXrayInstance struct {
	startErr   error
	closeCalls int
}

func (instance *stubXrayInstance) Start() error {
	return instance.startErr
}

func (instance *stubXrayInstance) Close() error {
	instance.closeCalls++
	return nil
}

type stubConn struct {
	reader      io.Reader
	writer      io.Writer
	deadlineErr error
	closed      bool
}

func (conn *stubConn) Read(p []byte) (int, error) {
	if conn.reader == nil {
		return 0, io.EOF
	}
	return conn.reader.Read(p)
}

func (conn *stubConn) Write(p []byte) (int, error) {
	if conn.writer == nil {
		return len(p), nil
	}
	return conn.writer.Write(p)
}

func (conn *stubConn) Close() error {
	conn.closed = true
	return nil
}

func (conn *stubConn) LocalAddr() net.Addr {
	return stubAddr("local")
}

func (conn *stubConn) RemoteAddr() net.Addr {
	return stubAddr("remote")
}

func (conn *stubConn) SetDeadline(time.Time) error {
	return conn.deadlineErr
}

func (conn *stubConn) SetReadDeadline(time.Time) error {
	return conn.deadlineErr
}

func (conn *stubConn) SetWriteDeadline(time.Time) error {
	return conn.deadlineErr
}

type errWriter struct {
	err error
}

func (writer errWriter) Write([]byte) (int, error) {
	return 0, writer.err
}

func newReadableStubConn(data string) *stubConn {
	return &stubConn{reader: bytes.NewBufferString(data), writer: &bytes.Buffer{}}
}
