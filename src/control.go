package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

var errControlUnavailable = errors.New("control unavailable")

type ControlMsg struct {
	Action string `json:"action"`
	Config string `json:"config,omitempty"`
}

type ControlReply struct {
	OK      bool   `json:"ok"`
	Status  string `json:"status"`
	Config  string `json:"config,omitempty"`
	Message string `json:"message,omitempty"`
}

func (a *application) startControlListener() (net.Listener, error) {
	socketDir := filepath.Dir(a.paths.ControlSocket)
	if err := os.MkdirAll(socketDir, 0700); err != nil {
		return nil, fmt.Errorf("创建控制 socket 目录失败: %w", err)
	}

	if fileInfo, err := os.Lstat(a.paths.ControlSocket); err == nil {
		if fileInfo.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("控制 socket 路径已存在且不是 socket: %s", a.paths.ControlSocket)
		}

		if err := os.Remove(a.paths.ControlSocket); err != nil {
			return nil, fmt.Errorf("删除旧控制 socket 失败: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("检查控制 socket 失败: %w", err)
	}

	listener, err := net.Listen("unix", a.paths.ControlSocket)
	if err != nil {
		return nil, fmt.Errorf("控制 socket 监听失败: %w", err)
	}

	chmodPath := a.controlSocketChmod
	if chmodPath == nil {
		chmodPath = os.Chmod
	}

	if err := chmodPath(a.paths.ControlSocket, 0600); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("设置控制 socket 权限失败: %w", err)
	}

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go a.handleControlConn(conn)
		}
	}()

	return listener, nil
}

func (a *application) handleControlConn(conn net.Conn) {
	defer conn.Close()
	if a.controlTimeout > 0 {
		if err := conn.SetDeadline(time.Now().Add(a.controlTimeout)); err != nil {
			return
		}
	}

	var msg ControlMsg
	if err := json.NewDecoder(conn).Decode(&msg); err != nil {
		return
	}

	a.controlMu.Lock()
	defer a.controlMu.Unlock()

	encode := func(reply ControlReply) {
		_ = json.NewEncoder(conn).Encode(reply)
	}

	switch msg.Action {
	case "status":
		reply := ControlReply{OK: true}
		if a.runtime.IsRunning() {
			reply.Status = fmt.Sprintf("running (xray-core %s)", a.runtime.Version())
			reply.Config = a.activeConfigName()
		} else {
			reply.Status = "stopped"
		}
		encode(reply)

	case "stop":
		encode(ControlReply{OK: true, Status: "stopping"})
		if a.requestShutdown != nil {
			a.requestShutdown()
			return
		}

		a.runtime.Stop(a.paths.PIDFile)
		_ = os.Remove(a.paths.ControlSocket)

	case "restart":
		logger := a.logger()
		logger.Println("收到 restart 命令")
		a.runtime.Stop(a.paths.PIDFile)
		a.sleep(500 * time.Millisecond)

		if err := a.runtime.Start(a.paths.ActiveConfig, a.paths.PIDFile); err != nil {
			logger.Printf("重启失败: %v\n", err)
			encode(ControlReply{OK: false, Message: err.Error()})
			return
		}

		logger.Println("重启成功")
		encode(ControlReply{
			OK:     true,
			Status: fmt.Sprintf("running (xray-core %s)", a.runtime.Version()),
			Config: a.activeConfigName(),
		})

	case "switch":
		logger := a.logger()
		logger.Printf("切换配置到: %s", msg.Config)

		if err := a.useConfig(msg.Config); err != nil {
			encode(ControlReply{OK: false, Message: err.Error()})
			return
		}

		a.runtime.Stop(a.paths.PIDFile)
		a.sleep(500 * time.Millisecond)

		if err := a.runtime.Start(a.paths.ActiveConfig, a.paths.PIDFile); err != nil {
			encode(ControlReply{OK: false, Message: err.Error()})
			return
		}

		encode(ControlReply{
			OK:     true,
			Status: fmt.Sprintf("running (xray-core %s)", a.runtime.Version()),
			Config: msg.Config,
		})

	default:
		encode(ControlReply{OK: false, Message: fmt.Sprintf("不支持的操作: %s", msg.Action)})
	}
}

func (a *application) sendControl(msg ControlMsg) (ControlReply, error) {
	if a.controlSender != nil {
		return a.controlSender(msg)
	}

	dialer := a.controlDialer
	if dialer == nil {
		dialer = net.DialTimeout
	}

	conn, err := dialer("unix", a.paths.ControlSocket, 3*time.Second)
	if err != nil {
		return ControlReply{}, errControlUnavailable
	}
	defer conn.Close()

	if a.controlTimeout > 0 {
		if err := conn.SetDeadline(time.Now().Add(a.controlTimeout)); err != nil {
			return ControlReply{}, err
		}
	}

	if err := json.NewEncoder(conn).Encode(msg); err != nil {
		return ControlReply{}, err
	}

	var reply ControlReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return ControlReply{}, err
	}

	return reply, nil
}

func (a *application) controlReachable() (bool, error) {
	_, err := a.sendControl(ControlMsg{Action: "status"})
	if err == nil {
		return true, nil
	}

	if errors.Is(err, errControlUnavailable) {
		return false, nil
	}

	return false, err
}

func (a *application) isRunningViaControl() bool {
	running, _ := a.controlReachable()
	return running
}
