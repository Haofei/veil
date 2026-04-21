package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"time"
)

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
	_ = os.Remove(a.paths.ControlSocket)

	listener, err := net.Listen("unix", a.paths.ControlSocket)
	if err != nil {
		return nil, fmt.Errorf("控制 socket 监听失败: %w", err)
	}

	if err := os.Chmod(a.paths.ControlSocket, 0600); err != nil {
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

	var msg ControlMsg
	if err := json.NewDecoder(conn).Decode(&msg); err != nil {
		return
	}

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
		go func() {
			a.sleep(100 * time.Millisecond)
			a.runtime.Stop(a.paths.PIDFile)
			_ = os.Remove(a.paths.ControlSocket)
			a.exit(0)
		}()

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

	conn, err := net.DialTimeout("unix", a.paths.ControlSocket, 3*time.Second)
	if err != nil {
		return ControlReply{}, fmt.Errorf("Veil 未运行")
	}
	defer conn.Close()

	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return ControlReply{}, err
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

func (a *application) isRunningViaControl() bool {
	_, err := a.sendControl(ControlMsg{Action: "status"})
	return err == nil
}
