package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"

	"github.com/xtls/xray-core/common/cmdarg"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
)

type xrayInstance interface {
	Start() error
	Close() error
}

var (
	loadXrayConfig = func(configPath string) (*core.Config, error) {
		return core.LoadConfig("auto", cmdarg.Arg{configPath})
	}
	newXrayInstance = func(cfg *core.Config) (xrayInstance, error) {
		return core.New(cfg)
	}
	writePIDFile = os.WriteFile
	processID    = os.Getpid
)

type xrayRuntime struct {
	mu       sync.Mutex
	instance xrayInstance
}

func (r *xrayRuntime) Start(configPath, pidFile string) error {
	if _, err := os.Stat(configPath); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("配置文件不存在 %s", configPath)
		}
		return fmt.Errorf("读取配置失败: %w", err)
	}

	cfg, err := loadXrayConfig(configPath)
	if err != nil {
		return fmt.Errorf("加载配置失败: %w", err)
	}

	instance, err := newXrayInstance(cfg)
	if err != nil {
		return fmt.Errorf("创建实例失败: %w", err)
	}

	if err := instance.Start(); err != nil {
		return fmt.Errorf("启动失败: %w", err)
	}

	if err := writePIDFile(pidFile, []byte(strconv.Itoa(processID())), 0600); err != nil {
		_ = instance.Close()
		return fmt.Errorf("写入 pid 失败: %w", err)
	}

	r.mu.Lock()
	if r.instance != nil {
		_ = r.instance.Close()
	}
	r.instance = instance
	r.mu.Unlock()

	runtime.GC()
	debug.FreeOSMemory()

	return nil
}

func (r *xrayRuntime) Stop(pidFile string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.instance != nil {
		_ = r.instance.Close()
		r.instance = nil
	}

	_ = os.Remove(pidFile)
}

func (r *xrayRuntime) IsRunning() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.instance != nil
}

func (r *xrayRuntime) Version() string {
	return core.Version()
}
