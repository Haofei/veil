package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	reconnectCheckInterval = 3 * time.Second
	reconnectThreshold     = 2
)

func (a *application) runDaemon() error {
	return a.daemonLauncher(a.binaryPath, a.paths.LogFile)
}

func (a *application) daemonMain() int {
	logHandle, err := os.OpenFile(a.paths.LogFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		fmt.Fprintf(a.errOut, "打开日志失败: %v\n", err)
		return 1
	}
	defer logHandle.Close()

	a.out = logHandle
	a.errOut = logHandle
	a.daemonLog = log.New(logHandle, "", log.LstdFlags)

	a.logger().Printf("\n=== %s 启动 %s ===", appName, time.Now().Format("2006-01-02 15:04:05"))

	if err := a.runtime.Start(a.paths.ActiveConfig, a.paths.PIDFile); err != nil {
		a.logger().Printf("启动失败: %v", err)
		return 1
	}

	a.logger().Printf("Veil 已启动 (xray-core %s, 配置: %s)", a.runtime.Version(), a.activeConfigName())

	listenerStarter := a.controlListenerStarter
	if listenerStarter == nil {
		listenerStarter = a.startControlListener
	}

	listener, err := listenerStarter()
	if err != nil {
		a.logger().Printf("控制 socket 失败: %v", err)
		return 1
	}
	defer listener.Close()

	shutdownCh := make(chan struct{}, 1)
	previousRequestShutdown := a.swapRequestShutdown(func() {
		select {
		case shutdownCh <- struct{}{}:
		default:
		}
	})
	defer func() {
		a.swapRequestShutdown(previousRequestShutdown)
	}()

	sigCh := make(chan os.Signal, 1)
	notify := a.signalNotify
	if notify == nil {
		notify = signal.Notify
	}
	stopNotify := a.signalStop
	if stopNotify == nil {
		stopNotify = signal.Stop
	}
	notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer stopNotify(sigCh)

	reconnectStop := make(chan struct{})
	closeReconnectStop := func() {
		if reconnectStop != nil {
			close(reconnectStop)
			reconnectStop = nil
		}
	}
	defer closeReconnectStop()
	reconnectFn := a.reconnectSignalFn
	if reconnectFn == nil {
		reconnectFn = func(interval time.Duration, threshold int) <-chan struct{} {
			return a.reconnectSignalUntil(interval, threshold, reconnectStop)
		}
	}
	reconnectCh := reconnectFn(reconnectCheckInterval, reconnectThreshold)

	stopDaemon := func(reason string) int {
		if reason != "" {
			a.logger().Println(reason)
		}
		a.runtime.Stop(a.paths.PIDFile)
		_ = os.Remove(a.paths.ControlSocket)
		return 0
	}

	for {
		select {
		case sig := <-sigCh:
			return stopDaemon(fmt.Sprintf("收到信号: %v", sig))

		case <-shutdownCh:
			return stopDaemon("收到 stop 命令，正在退出")

		case <-reconnectCh:
			a.logger().Printf("检测到 xray 异常退出，5秒后自动重连...")
			closeReconnectStop()
			reconnectStop = make(chan struct{})
			a.sleep(5 * time.Second)
			a.runtime.Stop(a.paths.PIDFile)

			if err := a.runtime.Start(a.paths.ActiveConfig, a.paths.PIDFile); err != nil {
				a.logger().Printf("自动重连失败: %v，10秒后重试...", err)
				a.sleep(10 * time.Second)
				a.runtime.Stop(a.paths.PIDFile)

				if err := a.runtime.Start(a.paths.ActiveConfig, a.paths.PIDFile); err != nil {
					a.logger().Printf("自动重连再次失败: %v，放弃", err)
					_ = os.Remove(a.paths.ControlSocket)
					return 1
				}
			}

			a.logger().Printf("自动重连成功 (配置: %s)", a.activeConfigName())
			reconnectCh = reconnectFn(reconnectCheckInterval, reconnectThreshold)
		}
	}
}

func (a *application) reconnectSignal(interval time.Duration, threshold int) <-chan struct{} {
	return a.reconnectSignalUntil(interval, threshold, nil)
}

func (a *application) reconnectSignalUntil(interval time.Duration, threshold int, done <-chan struct{}) <-chan struct{} {
	ch := make(chan struct{}, 1)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		consecutiveFails := 0
		for {
			select {
			case <-ticker.C:
				if !a.runtime.IsRunning() {
					consecutiveFails++
					if consecutiveFails >= threshold {
						ch <- struct{}{}
						return
					}
					continue
				}

				consecutiveFails = 0

			case <-done:
				return
			}
		}
	}()

	return ch
}
