#!/bin/bash
# VPN 代理管理脚本 (xray + socks5)
# 用法: vpn.sh {start|stop|status|test|speed|restart}

set -euo pipefail

CONFIG="$HOME/vpn/config.json"
PROXY="socks5://127.0.0.1:1080"
PID_FILE="$HOME/vpn/vpn.pid"
LOG_FILE="$HOME/vpn/vpn.log"

# ── 前置检查 ──────────────────────────────────────────

check_xray() {
    if ! command -v xray &>/dev/null; then
        echo "错误: xray 未安装"
        echo ""
        echo "安装方式 (选一个):"
        echo "  brew install xray"
        echo "  bash -c \"\$(curl -L https://github.com/XTLS/Xray-install/raw/main/install-release.sh)\" @ install"
        return 1
    fi
}

# ── 工具函数 ──────────────────────────────────────────

read_pid() {
    if [ -f "$PID_FILE" ]; then cat "$PID_FILE"; else echo ""; fi
}

is_running() {
    local pid
    pid=$(read_pid)
    [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
}

ensure_running() {
    if ! is_running; then
        echo "VPN 未运行，正在启动..."
        start
        sleep 1
    fi
}

# ── 主命令 ──────────────────────────────────────────

start() {
    check_xray || return 1

    if is_running; then
        echo "VPN 已在运行 (PID $(read_pid))"
        return 1
    fi

    if ! [ -f "$CONFIG" ]; then
        echo "错误: 配置文件不存在 $CONFIG"
        return 1
    fi

    echo "正在启动 VPN..."
    nohup xray run -c "$CONFIG" >> "$LOG_FILE" 2>&1 &
    local pid=$!
    echo "$pid" > "$PID_FILE"

    sleep 2
    if kill -0 "$pid" 2>/dev/null; then
        echo "VPN 已启动 (PID $pid)"
        echo "SOCKS5 代理: 127.0.0.1:1080"
    else
        echo "启动失败，查看日志: $LOG_FILE"
        rm -f "$PID_FILE"
        return 1
    fi
}

stop() {
    local pid
    pid=$(read_pid)

    if [ -z "$pid" ]; then
        echo "VPN 未运行"
        return 0
    fi

    if kill -0 "$pid" 2>/dev/null; then
        kill "$pid"
        echo "VPN 已停止 (原 PID $pid)"
    else
        echo "VPN 未运行 (残留 PID 已清理)"
    fi
    rm -f "$PID_FILE"
}

status() {
    if is_running; then
        echo "VPN 运行中 (PID $(read_pid))"
        echo "代理: $PROXY"
    else
        echo "VPN 未运行"
        rm -f "$PID_FILE" 2>/dev/null || true
    fi
}

test_vpn() {
    ensure_running
    echo "=== 连通性测试 ==="

    echo ""
    echo "--- 出口 IP ---"
    local ip
    ip=$(curl -x "$PROXY" -sf --connect-timeout 10 https://api.ipify.org 2>/dev/null) && \
        echo "出口 IP: $ip" || { echo "获取 IP 失败"; return 1; }

    echo ""
    echo "--- Google ---"
    local code
    code=$(curl -x "$PROXY" -sf -o /dev/null -w "%{http_code}" --connect-timeout 10 https://www.google.com 2>/dev/null) && \
        echo "Google: OK ($code)" || echo "Google: FAIL ($code)"

    echo ""
    echo "--- 延迟 ---"
    local latency
    latency=$(curl -x "$PROXY" -sf -o /dev/null -w "%{time_total}" --connect-timeout 10 https://www.apple.com 2>/dev/null) && \
        echo "apple.com: ${latency}s" || echo "apple.com: 超时"
}

speed() {
    ensure_running
    echo "=== 测速 ==="

    # 延迟测试 (5次取平均)
    echo ""
    echo "--- 延迟 (5次平均) ---"
    local total=0 i=0
    for i in 1 2 3 4 5; do
        local t
        t=$(curl -x "$PROXY" -sf -o /dev/null -w "%{time_starttransfer}" --connect-timeout 10 https://www.google.com 2>/dev/null) || { echo "  #$i: 超时"; continue; }
        printf "  #%d: %ss\n" "$i" "$t"
        total=$(awk "BEGIN {print $total + $t}")
    done
    local avg
    avg=$(awk "BEGIN {printf \"%.3f\", $total / 5}")
    echo "  平均: ${avg}s"

    # 下载测速
    echo ""
    _dl_test "10MB" 10000000 30
    _dl_test "50MB" 50000000 60

    echo ""
    echo "=== 汇总 ==="
    echo "  平均延迟: ${avg}s"
}

# ── 内部函数 ──────────────────────────────────────────

# 下载测速 (label, bytes, max_time)
_dl_test() {
    local label=$1 bytes=$2 max_time=$3
    echo "--- 下载 ($label) ---"

    local result
    result=$(curl -x "$PROXY" -sf -o /dev/null \
        -w "%{speed_download} %{time_total} %{size_download}" \
        "https://speed.cloudflare.com/__down?bytes=$bytes" \
        --connect-timeout 15 --max-time "$max_time" 2>/dev/null)

    if [ -z "$result" ]; then
        echo "  测试失败"
        return
    fi

    local speed_bps time_s size_bytes
    speed_bps=$(echo "$result" | awk '{print $1}')
    time_s=$(echo "$result" | awk '{print $2}')
    size_bytes=$(echo "$result" | awk '{print $3}')

    local speed_mb mbps size_mb
    speed_mb=$(awk "BEGIN {printf \"%.2f\", $speed_bps / 1048576}")
    mbps=$(awk "BEGIN {printf \"%.1f\", $speed_bps * 8 / 1048576}")
    size_mb=$(awk "BEGIN {printf \"%.1f\", $size_bytes / 1048576}")

    echo "  大小: ${size_mb} MB | 速度: ${speed_mb} MB/s (${mbps} Mbps) | 耗时: ${time_s}s"
}

# ── 入口 ──────────────────────────────────────────────

case "${1:-}" in
    start)   start   ;;
    stop)    stop    ;;
    status)  status  ;;
    test)    test_vpn ;;
    speed)   speed   ;;
    restart) stop; sleep 1; start ;;
    *)
        echo "用法: $0 {start|stop|status|test|speed|restart}"
        echo ""
        echo "  start    启动代理"
        echo "  stop     停止代理"
        echo "  status   查看状态"
        echo "  test     测试连通性"
        echo "  speed    测速 (延迟 + 下载)"
        echo "  restart  重启代理"
        exit 1
        ;;
esac
