# veil

Veil 代理管理工具，Go 实现，基于 xray-core + SOCKS5。

## 安装

```bash
cd go
go build -o /usr/local/bin/veil .
```

## 用法

```bash
# 启动代理 (后台 daemon 常驻)
veil start

# 停止代理
veil stop

# 重启代理
veil restart

# 查看运行状态
veil status

# 版本信息
veil version
```

## 配置管理

```bash
# 列出所有配置
veil list

# 切换配置 (运行中热切换，无需重启)
veil use <配置名>
```

## 测试 & 测速

```bash
# 连通性测试 (出口 IP / Google / 延迟)
veil test

# 测速 (5 次延迟平均 + 10MB/50MB 下载)
veil speed

# 所有节点延迟排行
veil ping
```

## 日志

```bash
# 查看最近 30 行日志
veil log

# 实时跟踪日志
veil log -f
```

## 系统代理 (macOS)

```bash
# 开启系统代理
veil proxy on

# 关闭系统代理
veil proxy off

# 查看系统代理状态
veil proxy status
```

## 配置文件

将 xray 配置文件放到 `~/veil/configs/*.json`：

```
~/veil/
├── configs/
│   ├── default.json    # 配置文件
│   ├── tokyo.json
│   └── sg.json
├── config.json         -> configs/default.json  (当前激活，symlink)
├── veil.pid
└── veil.log
```

- SOCKS5 代理监听 `127.0.0.1:1080`
- Unix socket 控制：`/tmp/veil-control.sock`
- 单二进制，Go 编译，无外部依赖

## 技术架构

```
main.go              入口
app.go               application 结构体 + 依赖注入
commands.go          所有 CLI 子命令
config.go            配置管理 (list/use/symlink 切换)
control.go           Unix socket 控制协议 (JSON RPC)
daemon.go            后台 daemon 启动/日志
logs.go              日志查看 + tail -f
network.go           HTTP 代理客户端 + 下载测速
ping.go              节点延迟测试
xray.go              xray-core 进程管理
```

- xray-core v26.3.27，VLESS 协议
- 依赖注入，所有外部依赖可 mock
- 并发安全 (xrayRuntime mutex)
- 48 个单元测试，-race 无竞态
