# vpn-script

VPN 代理管理脚本，基于 xray + SOCKS5。

## 用法

```bash
# 启动代理
./vpn.sh start

# 停止代理
./vpn.sh stop

# 查看状态
./vpn.sh status

# 连通性测试 (出口IP / Google / 延迟)
./vpn.sh test

# 测速 (延迟5次平均 + 10MB/50MB下载)
./vpn.sh speed

# 重启代理
./vpn.sh restart
```

## 配置

脚本读取 `~/vpn/config.json` 作为 xray 配置文件。
SOCKS5 代理监听 `127.0.0.1:1080`。

按需修改脚本顶部的变量即可：

```bash
CONFIG="$HOME/vpn/config.json"    # xray 配置路径
PROXY="socks5://127.0.0.1:1080"   # 代理地址
PID_FILE="$HOME/vpn/vpn.pid"      # PID 文件
LOG_FILE="$HOME/vpn/vpn.log"      # 日志文件
```
