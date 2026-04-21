package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/xtls/xray-core/common/cmdarg"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
)

// ── 常量 & 全局变量 ────────────────────────────────────

const (
	defaultProxy = "127.0.0.1:1080"
	appName      = "vpn"
	appVersion   = "2.0.0"
)

var (
	homeDir   string
	vpnDir    string
	configDir string   // ~/vpn/configs/
	activeCfg string   // ~/vpn/configs/<name>.json (当前激活)
	proxy     string   // 127.0.0.1:1080
	pidFile   string   // ~/vpn/vpn.pid
	logFile   string   // ~/vpn/vpn.log

	controlSocket = "/tmp/vpn-control.sock"

	xrayInstance *core.Instance
	xrayMu       sync.Mutex

	// daemon 内部 logger
	daemonLog *log.Logger
)

func init() {
	homeDir, _ = os.UserHomeDir()
	vpnDir = filepath.Join(homeDir, "vpn")
	configDir = filepath.Join(vpnDir, "configs")
	activeCfg = filepath.Join(vpnDir, "config.json") // 兼容：仍然读取这个
	proxy = defaultProxy
	pidFile = filepath.Join(vpnDir, "vpn.pid")
	logFile = filepath.Join(vpnDir, "vpn.log")
}

// ── 配置管理 (多配置) ──────────────────────────────────

func ensureConfigDir() {
	os.MkdirAll(configDir, 0755)
}

func listConfigs() []string {
	ensureConfigDir()
	entries, err := os.ReadDir(configDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, strings.TrimSuffix(e.Name(), ".json"))
		}
	}
	sort.Strings(names)
	return names
}

func configPath(name string) string {
	return filepath.Join(configDir, name+".json")
}

func activeConfigName() string {
	link := activeCfg
	if target, err := os.Readlink(link); err == nil {
		base := filepath.Base(target)
		return strings.TrimSuffix(base, ".json")
	}
	// 如果不是软链接，检查 config.json 是否在 configs/ 目录存在
	if fi, err := os.Stat(link); err == nil && fi.Mode().IsRegular() {
		return "default"
	}
	return ""
}

func useConfig(name string) error {
	ensureConfigDir()
	src := configPath(name)
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return fmt.Errorf("配置 %q 不存在 (可用: %s)", name, strings.Join(listConfigs(), ", "))
	}
	os.Remove(activeCfg)
	return os.Symlink(src, activeCfg)
}

// ── Xray 进程内管理 ────────────────────────────────────

func startXray() error {
	if _, err := os.Stat(activeCfg); os.IsNotExist(err) {
		return fmt.Errorf("配置文件不存在 %s", activeCfg)
	}

	configFiles := cmdarg.Arg{activeCfg}
	cfg, err := core.LoadConfig("auto", configFiles)
	if err != nil {
		return fmt.Errorf("加载配置失败: %w", err)
	}

	instance, err := core.New(cfg)
	if err != nil {
		return fmt.Errorf("创建实例失败: %w", err)
	}

	if err := instance.Start(); err != nil {
		return fmt.Errorf("启动失败: %w", err)
	}

	xrayMu.Lock()
	xrayInstance = instance
	xrayMu.Unlock()

	os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0644)

	runtime.GC()
	debug.FreeOSMemory()

	return nil
}

func stopXray() {
	xrayMu.Lock()
	defer xrayMu.Unlock()
	if xrayInstance != nil {
		xrayInstance.Close()
		xrayInstance = nil
	}
	os.Remove(pidFile)
}

func isXrayRunning() bool {
	xrayMu.Lock()
	defer xrayMu.Unlock()
	return xrayInstance != nil
}

// ── 控制协议 (Unix Socket) ────────────────────────────

type ControlMsg struct {
	Action string `json:"action"` // status | stop | restart | switch
	Config string `json:"config,omitempty"`
}

type ControlReply struct {
	OK      bool   `json:"ok"`
	Status  string `json:"status"`
	Config  string `json:"config,omitempty"`
	Message string `json:"message,omitempty"`
}

func startControlListener() error {
	os.Remove(controlSocket)

	l, err := net.Listen("unix", controlSocket)
	if err != nil {
		return fmt.Errorf("控制 socket 监听失败: %w", err)
	}
	os.Chmod(controlSocket, 0600)

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go handleControlConn(conn)
		}
	}()

	return nil
}

func handleControlConn(conn net.Conn) {
	defer conn.Close()

	var msg ControlMsg
	if err := json.NewDecoder(conn).Decode(&msg); err != nil {
		return
	}

	switch msg.Action {
	case "status":
		xrayMu.Lock()
		running := xrayInstance != nil
		xrayMu.Unlock()
		reply := ControlReply{OK: true}
		if running {
			reply.Status = fmt.Sprintf("running (xray-core %s)", core.Version())
			reply.Config = activeConfigName()
		} else {
			reply.Status = "stopped"
		}
		json.NewEncoder(conn).Encode(reply)

	case "stop":
		reply := ControlReply{OK: true, Status: "stopping"}
		json.NewEncoder(conn).Encode(reply)
		go func() {
			time.Sleep(100 * time.Millisecond)
			stopXray()
			os.Remove(controlSocket)
			os.Exit(0)
		}()

	case "restart":
		daemonLog.Println("收到 restart 命令")
		stopXray()
		time.Sleep(500 * time.Millisecond)
		if err := startXray(); err != nil {
			daemonLog.Printf("重启失败: %v\n", err)
			json.NewEncoder(conn).Encode(ControlReply{OK: false, Message: err.Error()})
			return
		}
		daemonLog.Printf("重启成功")
		json.NewEncoder(conn).Encode(ControlReply{
			OK:     true,
			Status: fmt.Sprintf("running (xray-core %s)", core.Version()),
			Config: activeConfigName(),
		})

	case "switch":
		daemonLog.Printf("切换配置到: %s", msg.Config)
		if err := useConfig(msg.Config); err != nil {
			json.NewEncoder(conn).Encode(ControlReply{OK: false, Message: err.Error()})
			return
		}
		stopXray()
		time.Sleep(500 * time.Millisecond)
		if err := startXray(); err != nil {
			json.NewEncoder(conn).Encode(ControlReply{OK: false, Message: err.Error()})
			return
		}
		json.NewEncoder(conn).Encode(ControlReply{
			OK:     true,
			Status: fmt.Sprintf("running (xray-core %s)", core.Version()),
			Config: msg.Config,
		})
	}
}

func sendControl(msg ControlMsg) (ControlReply, error) {
	conn, err := net.DialTimeout("unix", controlSocket, 3*time.Second)
	if err != nil {
		return ControlReply{}, fmt.Errorf("VPN 未运行")
	}
	defer conn.Close()

	conn.SetDeadline(time.Now().Add(30 * time.Second))

	if err := json.NewEncoder(conn).Encode(msg); err != nil {
		return ControlReply{}, err
	}

	var reply ControlReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return ControlReply{}, err
	}
	return reply, nil
}

// ── 工具函数 ──────────────────────────────────────────

func isRunningViaControl() bool {
	_, err := sendControl(ControlMsg{Action: "status"})
	return err == nil
}

func ensureRunning() {
	if !isRunningViaControl() {
		fmt.Println("VPN 未运行，正在启动...")
		startCmd()
		time.Sleep(2 * time.Second)
	}
}

func proxyHTTPClient(timeout time.Duration) *http.Client {
	host := proxy
	if strings.HasPrefix(host, "socks5://") {
		host = strings.TrimPrefix(host, "socks5://")
	}
	proxyURL := &url.URL{Scheme: "socks5", Host: host}

	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
			DialContext: (&net.Dialer{
				Timeout: 10 * time.Second,
			}).DialContext,
		},
		Timeout: timeout,
	}
}

// ── Daemon 模式 ────────────────────────────────────────

func runDaemon() {
	args := []string{os.Args[0], "_daemon"}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, _ = os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	cmd.Stderr = cmd.Stdout
	cmd.Start()
}

func daemonMain() {
	logF, _ := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	os.Stdout = logF
	os.Stderr = logF
	daemonLog = log.New(logF, "", log.LstdFlags)

	daemonLog.Printf("\n=== %s 启动 %s ===", appName, time.Now().Format("2006-01-02 15:04:05"))

	if err := startXray(); err != nil {
		daemonLog.Printf("启动失败: %v", err)
		os.Exit(1)
	}

	daemonLog.Printf("VPN 已启动 (xray-core %s, 配置: %s)", core.Version(), activeConfigName())

	if err := startControlListener(); err != nil {
		daemonLog.Printf("控制 socket 失败: %v", err)
		os.Exit(1)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// [功能1] 自动重连：监控 xray 健康，挂了自动拉起
	reconnectCh := make(chan struct{})
	go func() {
		consecutiveFails := 0
		for {
			time.Sleep(3 * time.Second)
			xrayMu.Lock()
			running := xrayInstance != nil
			xrayMu.Unlock()
			if !running {
				consecutiveFails++
				if consecutiveFails >= 2 {
					reconnectCh <- struct{}{}
					return
				}
			} else {
				consecutiveFails = 0
			}
		}
	}()

	for {
		select {
		case sig := <-sigCh:
			daemonLog.Printf("收到信号: %v", sig)
			stopXray()
			os.Remove(controlSocket)
			return

		case <-reconnectCh:
			daemonLog.Printf("检测到 xray 异常退出，5秒后自动重连...")
			time.Sleep(5 * time.Second)
			stopXray()
			if err := startXray(); err != nil {
				daemonLog.Printf("自动重连失败: %v，10秒后重试...", err)
				time.Sleep(10 * time.Second)
				// 再次尝试
				stopXray()
				if err := startXray(); err != nil {
					daemonLog.Printf("自动重连再次失败: %v，放弃", err)
					os.Remove(controlSocket)
					os.Exit(1)
				}
			}
			daemonLog.Printf("自动重连成功 (配置: %s)", activeConfigName())
			// 重置 reconnectCh 的 goroutine
			go func() {
				consecutiveFails := 0
				for {
					time.Sleep(3 * time.Second)
					xrayMu.Lock()
					running := xrayInstance != nil
					xrayMu.Unlock()
					if !running {
						consecutiveFails++
						if consecutiveFails >= 2 {
							reconnectCh <- struct{}{}
							return
						}
					} else {
						consecutiveFails = 0
					}
				}
			}()
		}
	}
}

// ── CLI 命令 ──────────────────────────────────────────

func startCmd() {
	if isRunningViaControl() {
		fmt.Println("VPN 已在运行")
		return
	}

	if _, err := os.Stat(activeCfg); os.IsNotExist(err) {
		// 没有配置，检查 configs/ 目录
		configs := listConfigs()
		if len(configs) == 0 {
			fmt.Printf("错误: 没有配置文件\n")
			fmt.Printf("请将配置放到 %s/*.json\n", configDir)
			fmt.Printf("然后运行: %s use <配置名>\n", os.Args[0])
			os.Exit(1)
		}
		fmt.Printf("错误: 未激活配置\n")
		fmt.Printf("可用配置: %s\n", strings.Join(configs, ", "))
		fmt.Printf("运行: %s use <配置名>\n", os.Args[0])
		os.Exit(1)
	}

	runDaemon()
	time.Sleep(2 * time.Second)

	if isRunningViaControl() {
		reply, _ := sendControl(ControlMsg{Action: "status"})
		fmt.Printf("VPN 已启动 [%s, 配置: %s]\n", reply.Status, reply.Config)
		fmt.Printf("SOCKS5 代理: %s\n", proxy)
	} else {
		fmt.Printf("启动失败，查看日志: %s\n", logFile)
		os.Exit(1)
	}
}

func stopCmd() {
	reply, err := sendControl(ControlMsg{Action: "stop"})
	if err != nil {
		fmt.Println("VPN 未运行")
		os.Remove(pidFile)
		return
	}
	if reply.OK {
		fmt.Println("VPN 已停止")
	}
	os.Remove(pidFile)
	time.Sleep(500 * time.Millisecond)
	os.Remove(controlSocket)
}

func statusCmd() {
	reply, err := sendControl(ControlMsg{Action: "status"})
	if err != nil {
		fmt.Println("VPN 未运行")
		os.Remove(pidFile)
		return
	}
	fmt.Printf("VPN 运行中 [%s, 配置: %s]\n", reply.Status, reply.Config)
	fmt.Printf("代理: socks5://%s\n", proxy)
}

func testCmd() {
	ensureRunning()
	fmt.Println("=== 连通性测试 ===")

	client := proxyHTTPClient(15 * time.Second)

	fmt.Println()
	fmt.Println("--- 出口 IP ---")
	if ip, err := fetchString(client, "https://api.ipify.org"); err == nil {
		fmt.Printf("出口 IP: %s\n", ip)
	} else {
		fmt.Println("获取 IP 失败")
		os.Exit(1)
	}

	fmt.Println()
	fmt.Println("--- Google ---")
	if code, err := fetchStatus(client, "https://www.google.com"); err == nil && code == 200 {
		fmt.Printf("Google: OK (%d)\n", code)
	} else {
		fmt.Printf("Google: FAIL (%v)\n", err)
	}

	fmt.Println()
	fmt.Println("--- 延迟 ---")
	if latency, err := fetchLatency(client, "https://www.apple.com"); err == nil {
		fmt.Printf("apple.com: %.3fs\n", latency.Seconds())
	} else {
		fmt.Println("apple.com: 超时")
	}
}

func speedCmd() {
	ensureRunning()
	fmt.Println("=== 测速 ===")

	client := proxyHTTPClient(120 * time.Second)

	fmt.Println()
	fmt.Println("--- 延迟 (5次平均) ---")
	var total time.Duration
	for i := 1; i <= 5; i++ {
		lat, err := fetchLatency(client, "https://www.google.com")
		if err != nil {
			fmt.Printf("  #%d: 超时\n", i)
			continue
		}
		fmt.Printf("  #%d: %.3fs\n", i, lat.Seconds())
		total += lat
	}
	avg := total / 5
	fmt.Printf("  平均: %.3fs\n", avg.Seconds())

	fmt.Println()
	dlTest(client, "10MB", 10_000_000)
	dlTest(client, "50MB", 50_000_000)

	fmt.Println()
	fmt.Println("=== 汇总 ===")
	fmt.Printf("  平均延迟: %.3fs\n", avg.Seconds())
}

func versionCmd() {
	fmt.Printf("%s %s (xray-core %s)\n", appName, appVersion, core.Version())
}

// [功能2] 多配置切换
func listCmd() {
	configs := listConfigs()
	if len(configs) == 0 {
		fmt.Printf("没有配置文件\n")
		fmt.Printf("请将配置放到 %s/*.json\n", configDir)
		return
	}

	active := activeConfigName()
	fmt.Println("可用配置:")
	for _, name := range configs {
		marker := "  "
		if name == active {
			marker = "* "
		}
		fmt.Printf("  %s%s\n", marker, name)
	}
}

func useCmd(name string) {
	if isRunningViaControl() {
		// 运行中，通过 socket 切换
		reply, err := sendControl(ControlMsg{Action: "switch", Config: name})
		if err != nil {
			fmt.Printf("切换失败: %v\n", err)
			os.Exit(1)
		}
		if !reply.OK {
			fmt.Printf("切换失败: %s\n", reply.Message)
			os.Exit(1)
		}
		fmt.Printf("已切换到 %s (热切换，无需重启)\n", name)
	} else {
		// 未运行，只设置软链接
		if err := useConfig(name); err != nil {
			fmt.Printf("错误: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("已选择 %s (下次 start 时生效)\n", name)
	}
}

// [功能4] 日志查看
func logCmd(follow bool) {
	f, err := os.Open(logFile)
	if err != nil {
		fmt.Printf("日志文件不存在: %s\n", logFile)
		return
	}
	defer f.Close()

	if follow {
		// 先输出最后 50 行
		lines := tailFile(f, 50)
		for _, line := range lines {
			fmt.Println(line)
		}
		// 然后实时跟踪
		f.Seek(0, 2) // 跳到末尾
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fmt.Println(scanner.Text())
		}
	} else {
		// 输出最后 30 行
		lines := tailFile(f, 30)
		for _, line := range lines {
			fmt.Println(line)
		}
	}
}

func tailFile(f *os.File, n int) []string {
	stat, _ := f.Stat()
	size := stat.Size()
	buf := make([]byte, 4096)
	var lines []string

	// 从文件末尾往前读
	pos := size
	newlines := 0
	for pos > 0 && newlines < n+1 {
		readSize := int64(len(buf))
		if pos < readSize {
			readSize = pos
		}
		pos -= readSize
		f.ReadAt(buf[:readSize], pos)
		for i := readSize - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				newlines++
				if newlines >= n+1 {
					break
				}
			}
		}
	}

	// 重新从 pos 开始读
	f.Seek(pos, 0)
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// [功能5] 延迟排行
func pingCmd() {
	configs := listConfigs()
	if len(configs) == 0 {
		fmt.Println("没有配置文件")
		return
	}

	fmt.Printf("测试 %d 个节点的延迟...\n\n", len(configs))

	type result struct {
		name    string
		latency time.Duration
		err     error
	}

	results := make(chan result, len(configs))
	var wg sync.WaitGroup

	for _, name := range configs {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			lat, err := pingConfig(name)
			results <- result{name: name, latency: lat, err: err}
		}(name)
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	var sorted []result
	for r := range results {
		sorted = append(sorted, r)
	}

	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].err != nil && sorted[j].err == nil {
			return false
		}
		if sorted[i].err == nil && sorted[j].err != nil {
			return true
		}
		return sorted[i].latency < sorted[j].latency
	})

	fmt.Println("节点延迟排行:")
	fmt.Println(strings.Repeat("-", 40))
	for i, r := range sorted {
		marker := "  "
		if r.name == activeConfigName() {
			marker = "* "
		}
		if r.err != nil {
			fmt.Printf("  %s%2d. %-20s FAIL\n", marker, i+1, r.name)
		} else {
			fmt.Printf("  %s%2d. %-20s %.0fms\n", marker, i+1, r.name, r.latency.Seconds()*1000)
		}
	}
}

func pingConfig(name string) (time.Duration, error) {
	cfgPath := configPath(name)
	configFiles := cmdarg.Arg{cfgPath}
	cfg, err := core.LoadConfig("auto", configFiles)
	if err != nil {
		return 0, fmt.Errorf("加载失败: %w", err)
	}

	instance, err := core.New(cfg)
	if err != nil {
		return 0, fmt.Errorf("创建实例失败: %w", err)
	}
	if err := instance.Start(); err != nil {
		return 0, fmt.Errorf("启动失败: %w", err)
	}
	defer instance.Close()

	// 临时测试: 通过代理访问 Google 测延迟
	host := proxy
	if strings.HasPrefix(host, "socks5://") {
		host = strings.TrimPrefix(host, "socks5://")
	}
	proxyURL := &url.URL{Scheme: "socks5", Host: host}
	client := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
			DialContext: (&net.Dialer{
				Timeout: 10 * time.Second,
			}).DialContext,
		},
		Timeout: 10 * time.Second,
	}

	lat, err := fetchLatency(client, "https://www.google.com")
	if err != nil {
		return 0, err
	}
	return lat, nil
}

// [功能7] 系统代理设置 (macOS)
func proxyOnCmd() {
	if !isRunningViaControl() {
		fmt.Println("VPN 未运行，请先 start")
		os.Exit(1)
	}

	host := proxy
	if strings.HasPrefix(host, "socks5://") {
		host = strings.TrimPrefix(host, "socks5://")
	}
	parts := strings.Split(host, ":")
	if len(parts) != 2 {
		parts = []string{"127.0.0.1", "1080"}
	}

	// 设置 SOCKS 代理
	exec.Command("networksetup", "-setsocksfirewallproxy", "Wi-Fi", parts[0], parts[1]).Run()
	exec.Command("networksetup", "-setsocksfirewallproxystate", "Wi-Fi", "on").Run()

	// 设置 HTTP 代理 (通过 SOCKS 转)
	exec.Command("networksetup", "-setwebproxy", "Wi-Fi", parts[0], parts[1]).Run()
	exec.Command("networksetup", "-setwebproxystate", "Wi-Fi", "on").Run()
	exec.Command("networksetup", "-setsecurewebproxy", "Wi-Fi", parts[0], parts[1]).Run()
	exec.Command("networksetup", "-setsecurewebproxystate", "Wi-Fi", "on").Run()

	fmt.Printf("系统代理已开启 (SOCKS5: %s)\n", host)
}

func proxyOffCmd() {
	exec.Command("networksetup", "-setsocksfirewallproxystate", "Wi-Fi", "off").Run()
	exec.Command("networksetup", "-setwebproxystate", "Wi-Fi", "off").Run()
	exec.Command("networksetup", "-setsecurewebproxystate", "Wi-Fi", "off").Run()
	fmt.Println("系统代理已关闭")
}

func proxyStatusCmd() {
	socksOut, _ := exec.Command("networksetup", "-getsocksfirewallproxy", "Wi-Fi").Output()
	socksStr := strings.TrimSpace(string(socksOut))
	enabled := strings.Contains(socksStr, "Enabled: Yes")
	if enabled {
		fmt.Printf("系统代理: 开启\n%s\n", socksStr)
	} else {
		fmt.Println("系统代理: 关闭")
	}
}

// ── 内部函数 ──────────────────────────────────────────

func dlTest(client *http.Client, label string, bytes int) {
	fmt.Printf("--- 下载 (%s) ---\n", label)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, "GET",
		fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", bytes), nil)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("  测试失败")
		return
	}
	defer resp.Body.Close()

	written, _ := io.Copy(io.Discard, resp.Body)
	elapsed := time.Since(start)

	sizeMB := float64(written) / 1048576
	speedBps := float64(written) / elapsed.Seconds()
	speedMB := speedBps / 1048576
	mbps := speedBps * 8 / 1048576

	fmt.Printf("  大小: %.1f MB | 速度: %.2f MB/s (%.1f Mbps) | 耗时: %.1fs\n",
		sizeMB, speedMB, mbps, elapsed.Seconds())
}

func fetchString(client *http.Client, rawURL string) (string, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return strings.TrimSpace(string(data)), nil
}

func fetchStatus(client *http.Client, rawURL string) (int, error) {
	resp, err := client.Get(rawURL)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func fetchLatency(client *http.Client, rawURL string) (time.Duration, error) {
	req, _ := http.NewRequest("GET", rawURL, nil)
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return time.Since(start), nil
}

func printUsage() {
	fmt.Printf("用法: %s <命令> [参数]\n", os.Args[0])
	fmt.Println()
	fmt.Println("  start          启动代理 (后台常驻)")
	fmt.Println("  stop           停止代理")
	fmt.Println("  restart        重启代理")
	fmt.Println("  status         查看状态")
	fmt.Println("  test           测试连通性")
	fmt.Println("  speed          测速 (延迟 + 下载)")
	fmt.Println("  version        版本信息")
	fmt.Println()
	fmt.Println("  list           列出所有配置")
	fmt.Println("  use <name>     切换配置 (运行中热切换)")
	fmt.Println()
	fmt.Println("  log            查看最近日志")
	fmt.Println("  log -f         实时跟踪日志")
	fmt.Println()
	fmt.Println("  ping           测试所有节点延迟并排行")
	fmt.Println()
	fmt.Println("  proxy on       开启系统代理")
	fmt.Println("  proxy off      关闭系统代理")
	fmt.Println("  proxy status   查看系统代理状态")
}

// ── 入口 ──────────────────────────────────────────────

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "_daemon" {
		daemonMain()
		return
	}

	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "start":
		startCmd()
	case "stop":
		stopCmd()
	case "status":
		statusCmd()
	case "test":
		testCmd()
	case "speed":
		speedCmd()
	case "restart":
		stopCmd()
		time.Sleep(1 * time.Second)
		startCmd()
	case "version":
		versionCmd()
	case "list":
		listCmd()
	case "use":
		if len(os.Args) < 3 {
			fmt.Println("用法: vpn use <配置名>")
			listCmd()
			os.Exit(1)
		}
		useCmd(os.Args[2])
	case "log":
		follow := len(os.Args) >= 3 && os.Args[2] == "-f"
		logCmd(follow)
	case "ping":
		pingCmd()
	case "proxy":
		if len(os.Args) < 3 {
			fmt.Println("用法: vpn proxy {on|off|status}")
			os.Exit(1)
		}
		switch os.Args[2] {
		case "on":
			proxyOnCmd()
		case "off":
			proxyOffCmd()
		case "status":
			proxyStatusCmd()
		default:
			fmt.Println("用法: vpn proxy {on|off|status}")
			os.Exit(1)
		}
	default:
		printUsage()
		os.Exit(1)
	}
}
