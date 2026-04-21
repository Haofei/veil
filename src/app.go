package main

import (
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultProxy = "127.0.0.1:1080"
	appName      = "veil"
	appVersion   = "2.0.0"
)

type appPaths struct {
	HomeDir       string
	VeilDir       string
	ConfigDir     string
	ActiveConfig  string
	PIDFile       string
	LogFile       string
	ControlSocket string
}

type xrayManager interface {
	Start(configPath, pidFile string) error
	Stop(pidFile string)
	IsRunning() bool
	Version() string
}

type daemonLauncher func(binaryPath, logFile string) error

type commandFactory func(name string, args ...string) *exec.Cmd

type application struct {
	paths                  appPaths
	controlMu              sync.Mutex
	proxy                  string
	out                    io.Writer
	errOut                 io.Writer
	sleep                  func(time.Duration)
	exit                   func(int)
	runtime                xrayManager
	daemonLog              *log.Logger
	daemonLauncher         daemonLauncher
	commandFactory         commandFactory
	controlSender          func(ControlMsg) (ControlReply, error)
	networkService         string
	binaryPath             string
	downloadURL            func(int) string
	proxyClient            func(string, time.Duration) *http.Client
	fetchStringFn          func(*http.Client, string) (string, error)
	fetchStatusFn          func(*http.Client, string) (int, error)
	fetchLatencyFn         func(*http.Client, string) (time.Duration, error)
	downloadRunner         func(*http.Client, string) (downloadMetrics, error)
	tailLogs               func(*os.File, int) ([]string, error)
	followLogs             func(*os.File, io.Writer, time.Duration, func(time.Duration)) error
	listConfigsFn          func() ([]string, error)
	controlTimeout         time.Duration
	controlListenerStarter func() (net.Listener, error)
	controlDialer          func(string, string, time.Duration) (net.Conn, error)
	controlSocketChmod     func(string, os.FileMode) error
	requestShutdown        func()
	reconnectSignalFn      func(time.Duration, int) <-chan struct{}
	signalNotify           func(chan<- os.Signal, ...os.Signal)
	signalStop             func(chan<- os.Signal)
}

func (a *application) swapRequestShutdown(fn func()) func() {
	a.controlMu.Lock()
	defer a.controlMu.Unlock()

	previous := a.requestShutdown
	a.requestShutdown = fn
	return previous
}

func newAppPaths(homeDir, controlSocket string) appPaths {
	veilDir := filepath.Join(homeDir, "veil")

	return appPaths{
		HomeDir:       homeDir,
		VeilDir:       veilDir,
		ConfigDir:     filepath.Join(veilDir, "configs"),
		ActiveConfig:  filepath.Join(veilDir, "config.json"),
		PIDFile:       filepath.Join(veilDir, "veil.pid"),
		LogFile:       filepath.Join(veilDir, "veil.log"),
		ControlSocket: controlSocket,
	}
}

func defaultAppPaths() appPaths {
	homeDir := defaultHomeDir()
	return newAppPaths(homeDir, filepath.Join(homeDir, appName, "control.sock"))
}

var userHomeDir = os.UserHomeDir

func defaultHomeDir() string {
	homeDir, err := userHomeDir()
	if err == nil && homeDir != "" {
		return homeDir
	}

	return os.TempDir()
}

func newApplication(paths appPaths) *application {
	binaryPath := appName
	if len(os.Args) > 0 && os.Args[0] != "" {
		binaryPath = os.Args[0]
	}

	app := &application{
		paths:              paths,
		proxy:              defaultProxy,
		out:                os.Stdout,
		errOut:             os.Stderr,
		sleep:              time.Sleep,
		exit:               os.Exit,
		runtime:            &xrayRuntime{},
		daemonLauncher:     defaultDaemonLauncher,
		commandFactory:     exec.Command,
		networkService:     "Wi-Fi",
		binaryPath:         binaryPath,
		downloadURL:        defaultDownloadURL,
		proxyClient:        proxyHTTPClient,
		fetchStringFn:      fetchString,
		fetchStatusFn:      fetchStatus,
		fetchLatencyFn:     fetchLatency,
		downloadRunner:     runDownloadTest,
		tailLogs:           tailFile,
		followLogs:         followFile,
		controlTimeout:     30 * time.Second,
		controlDialer:      net.DialTimeout,
		controlSocketChmod: os.Chmod,
	}
	app.listConfigsFn = app.listConfigs

	return app
}

func defaultDaemonLauncher(binaryPath, logFile string) error {
	logHandle, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	cmd := exec.Command(binaryPath, "_daemon")
	cmd.Stdout = logHandle
	cmd.Stderr = logHandle

	if err := cmd.Start(); err != nil {
		_ = logHandle.Close()
		return err
	}

	return logHandle.Close()
}

func (a *application) logger() *log.Logger {
	if a.daemonLog != nil {
		return a.daemonLog
	}

	return log.New(io.Discard, "", 0)
}

var defaultApp = newApplication(defaultAppPaths())
