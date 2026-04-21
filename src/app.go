package main

import (
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	defaultProxy = "127.0.0.1:1080"
	appName      = "vpn"
	appVersion   = "2.0.0"
)

type appPaths struct {
	HomeDir       string
	VPNDir        string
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
	paths          appPaths
	proxy          string
	out            io.Writer
	errOut         io.Writer
	sleep          func(time.Duration)
	exit           func(int)
	runtime        xrayManager
	daemonLog      *log.Logger
	daemonLauncher daemonLauncher
	commandFactory commandFactory
	controlSender  func(ControlMsg) (ControlReply, error)
	networkService string
	binaryPath     string
	downloadURL    func(int) string
}

func newAppPaths(homeDir, controlSocket string) appPaths {
	vpnDir := filepath.Join(homeDir, "vpn")

	return appPaths{
		HomeDir:       homeDir,
		VPNDir:        vpnDir,
		ConfigDir:     filepath.Join(vpnDir, "configs"),
		ActiveConfig:  filepath.Join(vpnDir, "config.json"),
		PIDFile:       filepath.Join(vpnDir, "vpn.pid"),
		LogFile:       filepath.Join(vpnDir, "vpn.log"),
		ControlSocket: controlSocket,
	}
}

func defaultAppPaths() appPaths {
	homeDir, _ := os.UserHomeDir()
	return newAppPaths(homeDir, "/tmp/vpn-control.sock")
}

func newApplication(paths appPaths) *application {
	binaryPath := appName
	if len(os.Args) > 0 && os.Args[0] != "" {
		binaryPath = os.Args[0]
	}

	return &application{
		paths:          paths,
		proxy:          defaultProxy,
		out:            os.Stdout,
		errOut:         os.Stderr,
		sleep:          time.Sleep,
		exit:           os.Exit,
		runtime:        &xrayRuntime{},
		daemonLauncher: defaultDaemonLauncher,
		commandFactory: exec.Command,
		networkService: "Wi-Fi",
		binaryPath:     binaryPath,
		downloadURL:    defaultDownloadURL,
	}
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
