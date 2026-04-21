package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

func (a *application) run(args []string) int {
	if len(args) > 0 && args[0] != "" {
		a.binaryPath = args[0]
	}

	if len(args) >= 2 && args[1] == "_daemon" {
		return a.daemonMain()
	}

	if len(args) < 2 {
		a.printUsage()
		return 1
	}

	switch args[1] {
	case "start":
		if err := a.startCmd(); err != nil {
			return 1
		}
	case "stop":
		_ = a.stopCmd()
	case "status":
		_ = a.statusCmd()
	case "test":
		if err := a.testCmd(); err != nil {
			return 1
		}
	case "speed":
		if err := a.speedCmd(); err != nil {
			return 1
		}
	case "restart":
		_ = a.stopCmd()
		a.sleep(1 * time.Second)
		if err := a.startCmd(); err != nil {
			return 1
		}
	case "version":
		a.versionCmd()
	case "list":
		if err := a.listCmd(); err != nil {
			return 1
		}
	case "use":
		if len(args) < 3 {
			fmt.Fprintf(a.errOut, "用法: %s use <配置名>\n", a.binaryPath)
			_ = a.listCmd()
			return 1
		}
		if err := a.useCmd(args[2]); err != nil {
			return 1
		}
	case "log":
		follow := len(args) >= 3 && args[2] == "-f"
		if err := a.logCmd(follow); err != nil {
			return 1
		}
	case "ping":
		if err := a.pingCmd(); err != nil {
			return 1
		}
	case "proxy":
		if len(args) < 3 {
			fmt.Fprintln(a.errOut, "用法: veil proxy {on|off|status}")
			return 1
		}

		switch args[2] {
		case "on":
			if err := a.proxyOnCmd(); err != nil {
				return 1
			}
		case "off":
			if err := a.proxyOffCmd(); err != nil {
				return 1
			}
		case "status":
			if err := a.proxyStatusCmd(); err != nil {
				return 1
			}
		default:
			fmt.Fprintln(a.errOut, "用法: veil proxy {on|off|status}")
			return 1
		}
	default:
		a.printUsage()
		return 1
	}

	return 0
}

func (a *application) printUsage() {
	fmt.Fprintf(a.out, "用法: %s <命令> [参数]\n", a.binaryPath)
	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "  start          启动代理 (后台常驻)")
	fmt.Fprintln(a.out, "  stop           停止代理")
	fmt.Fprintln(a.out, "  restart        重启代理")
	fmt.Fprintln(a.out, "  status         查看状态")
	fmt.Fprintln(a.out, "  test           测试连通性")
	fmt.Fprintln(a.out, "  speed          测速 (延迟 + 下载)")
	fmt.Fprintln(a.out, "  version        版本信息")
	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "  list           列出所有配置")
	fmt.Fprintln(a.out, "  use <name>     切换配置 (运行中热切换)")
	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "  log            查看最近日志")
	fmt.Fprintln(a.out, "  log -f         实时跟踪日志")
	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "  ping           测试所有节点延迟并排行")
	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "  proxy on       开启系统代理")
	fmt.Fprintln(a.out, "  proxy off      关闭系统代理")
	fmt.Fprintln(a.out, "  proxy status   查看系统代理状态")
}

func (a *application) ensureRunning() error {
	running, err := a.controlReachable()
	if err != nil {
		return err
	}

	if running {
		return nil
	}

	fmt.Fprintln(a.out, "Veil 未运行，正在启动...")
	if err := a.startCmd(); err != nil {
		return err
	}

	a.sleep(2 * time.Second)
	return nil
}

func (a *application) startCmd() error {
	running, err := a.controlReachable()
	if err != nil {
		fmt.Fprintf(a.errOut, "检查运行状态失败: %v\n", err)
		return err
	}

	if running {
		fmt.Fprintln(a.out, "Veil 已在运行")
		return nil
	}

	if _, err := os.Stat(a.paths.ActiveConfig); err != nil {
		if os.IsNotExist(err) {
			configs, listErr := a.listConfigs()
			if listErr != nil {
				fmt.Fprintf(a.errOut, "读取配置失败: %v\n", listErr)
				return listErr
			}

			if len(configs) == 0 {
				fmt.Fprintln(a.errOut, "错误: 没有配置文件")
				fmt.Fprintf(a.errOut, "请将配置放到 %s/*.json\n", a.paths.ConfigDir)
				fmt.Fprintf(a.errOut, "然后运行: %s use <配置名>\n", a.binaryPath)
				return fmt.Errorf("没有配置文件")
			}

			fmt.Fprintln(a.errOut, "错误: 未激活配置")
			fmt.Fprintf(a.errOut, "可用配置: %s\n", strings.Join(configs, ", "))
			fmt.Fprintf(a.errOut, "运行: %s use <配置名>\n", a.binaryPath)
			return fmt.Errorf("未激活配置")
		}

		fmt.Fprintf(a.errOut, "读取配置失败: %v\n", err)
		return err
	}

	if err := a.runDaemon(); err != nil {
		fmt.Fprintf(a.errOut, "启动后台进程失败: %v\n", err)
		return err
	}

	a.sleep(2 * time.Second)

	if a.isRunningViaControl() {
		reply, _ := a.sendControl(ControlMsg{Action: "status"})
		fmt.Fprintf(a.out, "Veil 已启动 [%s, 配置: %s]\n", reply.Status, reply.Config)
		fmt.Fprintf(a.out, "SOCKS5 代理: %s\n", a.proxy)
		return nil
	}

	fmt.Fprintf(a.errOut, "启动失败，查看日志: %s\n", a.paths.LogFile)
	return fmt.Errorf("veil 启动失败")
}

func (a *application) stopCmd() error {
	reply, err := a.sendControl(ControlMsg{Action: "stop"})
	if err != nil {
		if errors.Is(err, errControlUnavailable) {
			fmt.Fprintln(a.out, "Veil 未运行")
			return nil
		}

		fmt.Fprintf(a.errOut, "停止失败: %v\n", err)
		return err
	}

	if !reply.OK {
		stopErr := errors.New("停止失败")
		if reply.Message != "" {
			stopErr = errors.New(reply.Message)
		}

		fmt.Fprintf(a.errOut, "停止失败: %v\n", stopErr)
		return stopErr
	}

	fmt.Fprintln(a.out, "Veil 已停止")
	return nil
}

func (a *application) statusCmd() error {
	reply, err := a.sendControl(ControlMsg{Action: "status"})
	if err != nil {
		if errors.Is(err, errControlUnavailable) {
			fmt.Fprintln(a.out, "Veil 未运行")
			return nil
		}

		fmt.Fprintf(a.errOut, "读取状态失败: %v\n", err)
		return err
	}

	fmt.Fprintf(a.out, "Veil 运行中 [%s, 配置: %s]\n", reply.Status, reply.Config)
	fmt.Fprintf(a.out, "代理: socks5://%s\n", a.proxy)
	return nil
}

func (a *application) testCmd() error {
	if err := a.ensureRunning(); err != nil {
		return err
	}

	var firstErr error

	fmt.Fprintln(a.out, "=== 连通性测试 ===")
	client := a.proxyClient(a.proxy, 15*time.Second)

	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "--- 出口 IP ---")
	if ip, err := a.fetchStringFn(client, "https://api.ipify.org"); err == nil {
		fmt.Fprintf(a.out, "出口 IP: %s\n", ip)
	} else {
		fmt.Fprintln(a.out, "获取 IP 失败")
		firstErr = err
	}

	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "--- Google ---")
	code, err := a.fetchStatusFn(client, "https://www.google.com")
	switch {
	case err == nil && code == http.StatusOK:
		fmt.Fprintf(a.out, "Google: OK (%d)\n", code)
	case err != nil:
		fmt.Fprintf(a.out, "Google: FAIL (%v)\n", err)
		if firstErr == nil {
			firstErr = err
		}
	default:
		fmt.Fprintf(a.out, "Google: FAIL (%d)\n", code)
		if firstErr == nil {
			firstErr = fmt.Errorf("google status: %d", code)
		}
	}

	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "--- 延迟 ---")
	if latency, err := a.fetchLatencyFn(client, "https://www.apple.com"); err == nil {
		fmt.Fprintf(a.out, "apple.com: %.3fs\n", latency.Seconds())
	} else {
		fmt.Fprintln(a.out, "apple.com: 超时")
		if firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

func (a *application) speedCmd() error {
	if err := a.ensureRunning(); err != nil {
		return err
	}

	fmt.Fprintln(a.out, "=== 测速 ===")
	client := a.proxyClient(a.proxy, 120*time.Second)

	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "--- 延迟 (5次平均) ---")
	var samples []time.Duration
	for i := 1; i <= 5; i++ {
		latency, err := a.fetchLatencyFn(client, "https://www.google.com")
		if err != nil {
			fmt.Fprintf(a.out, "  #%d: 超时\n", i)
			continue
		}

		samples = append(samples, latency)
		fmt.Fprintf(a.out, "  #%d: %.3fs\n", i, latency.Seconds())
	}

	average, ok := averageLatency(samples)
	if ok {
		fmt.Fprintf(a.out, "  平均: %.3fs\n", average.Seconds())
	} else {
		fmt.Fprintln(a.out, "  平均: N/A")
	}

	fmt.Fprintln(a.out)
	a.downloadTest(client, "10MB", 10_000_000)
	fmt.Fprintln(a.out)
	a.downloadTest(client, "50MB", 50_000_000)

	fmt.Fprintln(a.out)
	fmt.Fprintln(a.out, "=== 汇总 ===")
	if ok {
		fmt.Fprintf(a.out, "  平均延迟: %.3fs\n", average.Seconds())
	} else {
		fmt.Fprintln(a.out, "  平均延迟: N/A")
	}

	return nil
}

func (a *application) downloadTest(client *http.Client, label string, bytes int) {
	fmt.Fprintf(a.out, "--- 下载 (%s) ---\n", label)

	metrics, err := a.downloadRunner(client, a.downloadURL(bytes))
	if err != nil {
		fmt.Fprintln(a.out, "  测试失败")
		return
	}

	fmt.Fprintf(a.out, "  大小: %.1f MB | 速度: %.2f MB/s (%.1f Mbps) | 耗时: %.1fs\n",
		metrics.sizeMB(),
		metrics.speedMBPS(),
		metrics.speedMbps(),
		metrics.Elapsed.Seconds(),
	)
}

func (a *application) versionCmd() {
	fmt.Fprintf(a.out, "%s %s (xray-core %s)\n", appName, appVersion, a.runtime.Version())
}

func (a *application) listCmd() error {
	configs, err := a.listConfigs()
	if err != nil {
		fmt.Fprintf(a.errOut, "读取配置失败: %v\n", err)
		return err
	}

	if len(configs) == 0 {
		fmt.Fprintln(a.out, "没有配置文件")
		fmt.Fprintf(a.out, "请将配置放到 %s/*.json\n", a.paths.ConfigDir)
		return nil
	}

	active := a.activeConfigName()
	fmt.Fprintln(a.out, "可用配置:")
	for _, name := range configs {
		prefix := "  "
		if name == active {
			prefix = "* "
		}
		fmt.Fprintf(a.out, "%s%s\n", prefix, name)
	}

	return nil
}

func (a *application) useCmd(name string) error {
	running, err := a.controlReachable()
	if err != nil {
		fmt.Fprintf(a.errOut, "检查运行状态失败: %v\n", err)
		return err
	}

	if running {
		reply, err := a.sendControl(ControlMsg{Action: "switch", Config: name})
		if err != nil {
			fmt.Fprintf(a.errOut, "切换失败: %v\n", err)
			return err
		}

		if !reply.OK {
			fmt.Fprintf(a.errOut, "切换失败: %s\n", reply.Message)
			return errors.New(reply.Message)
		}

		fmt.Fprintf(a.out, "已切换到 %s (热切换，无需重启)\n", name)
		return nil
	}

	if err := a.useConfig(name); err != nil {
		fmt.Fprintf(a.errOut, "错误: %v\n", err)
		return err
	}

	fmt.Fprintf(a.out, "已选择 %s (下次 start 时生效)\n", name)
	return nil
}

func (a *application) logCmd(follow bool) error {
	file, err := os.Open(a.paths.LogFile)
	if err != nil {
		fmt.Fprintf(a.out, "日志文件不存在: %s\n", a.paths.LogFile)
		return nil
	}
	defer file.Close()

	lineCount := 30
	if follow {
		lineCount = 50
	}

	lines, err := a.tailLogs(file, lineCount)
	if err != nil {
		fmt.Fprintf(a.errOut, "读取日志失败: %v\n", err)
		return err
	}

	for _, line := range lines {
		fmt.Fprintln(a.out, line)
	}

	if follow {
		return a.followLogs(file, a.out, 500*time.Millisecond, a.sleep)
	}

	return nil
}

func (a *application) pingCmd() error {
	configs, err := a.listConfigs()
	if err != nil {
		fmt.Fprintf(a.errOut, "读取配置失败: %v\n", err)
		return err
	}

	if len(configs) == 0 {
		fmt.Fprintln(a.out, "没有配置文件")
		return nil
	}

	fmt.Fprintf(a.out, "测试 %d 个节点的延迟...\n\n", len(configs))

	type result struct {
		name    string
		latency time.Duration
		err     error
	}

	results := make([]result, 0, len(configs))
	for _, name := range configs {
		latency, err := pingConfig(a.configPath(name))
		results = append(results, result{name: name, latency: latency, err: err})
	}

	sort.Slice(results, func(i, j int) bool {
		return pingResultLess(results[i].err, results[j].err, results[i].latency, results[j].latency)
	})

	active := a.activeConfigName()
	fmt.Fprintln(a.out, "节点延迟排行:")
	fmt.Fprintln(a.out, strings.Repeat("-", 40))
	for index, result := range results {
		prefix := "  "
		if result.name == active {
			prefix = "* "
		}

		if result.err != nil {
			fmt.Fprintf(a.out, "%s%2d. %-20s FAIL\n", prefix, index+1, result.name)
			continue
		}

		fmt.Fprintf(a.out, "%s%2d. %-20s %.0fms\n", prefix, index+1, result.name, result.latency.Seconds()*1000)
	}

	return nil
}

func (a *application) proxyOnCmd() error {
	running, err := a.controlReachable()
	if err != nil {
		fmt.Fprintf(a.errOut, "检查运行状态失败: %v\n", err)
		return err
	}

	if !running {
		fmt.Fprintln(a.errOut, "Veil 未运行，请先 start")
		return fmt.Errorf("veil 未运行")
	}

	host, port := splitProxyEndpoint(a.proxy)
	commands := [][]string{
		{"-setsocksfirewallproxy", a.networkService, host, port},
		{"-setsocksfirewallproxystate", a.networkService, "on"},
		{"-setwebproxy", a.networkService, host, port},
		{"-setwebproxystate", a.networkService, "on"},
		{"-setsecurewebproxy", a.networkService, host, port},
		{"-setsecurewebproxystate", a.networkService, "on"},
	}

	for _, args := range commands {
		if err := a.commandFactory("networksetup", args...).Run(); err != nil {
			fmt.Fprintf(a.errOut, "设置系统代理失败: %v\n", err)
			return err
		}
	}

	fmt.Fprintf(a.out, "系统代理已开启 (SOCKS5: %s:%s)\n", host, port)
	return nil
}

func (a *application) proxyOffCmd() error {
	commands := [][]string{
		{"-setsocksfirewallproxystate", a.networkService, "off"},
		{"-setwebproxystate", a.networkService, "off"},
		{"-setsecurewebproxystate", a.networkService, "off"},
	}

	for _, args := range commands {
		if err := a.commandFactory("networksetup", args...).Run(); err != nil {
			fmt.Fprintf(a.errOut, "关闭系统代理失败: %v\n", err)
			return err
		}
	}

	fmt.Fprintln(a.out, "系统代理已关闭")
	return nil
}

func (a *application) proxyStatusCmd() error {
	output, err := a.commandFactory("networksetup", "-getsocksfirewallproxy", a.networkService).Output()
	if err != nil {
		fmt.Fprintf(a.errOut, "读取系统代理状态失败: %v\n", err)
		return err
	}

	status := strings.TrimSpace(string(output))
	if proxyStatusEnabled(status) {
		fmt.Fprintf(a.out, "系统代理: 开启\n%s\n", status)
		return nil
	}

	fmt.Fprintln(a.out, "系统代理: 关闭")
	return nil
}

func proxyStatusEnabled(status string) bool {
	for _, line := range strings.Split(status, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}

		if !strings.EqualFold(strings.TrimSpace(key), "Enabled") {
			continue
		}

		switch strings.ToLower(strings.TrimSpace(value)) {
		case "yes", "on", "true":
			return true
		}

		return false
	}

	return false
}

func pingResultLess(leftErr, rightErr error, leftLatency, rightLatency time.Duration) bool {
	if leftErr != nil && rightErr == nil {
		return false
	}
	if leftErr == nil && rightErr != nil {
		return true
	}

	return leftLatency < rightLatency
}
