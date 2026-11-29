# HyperV 内网穿透服务端

这是随 HyperV 虚拟机管理器一起提供的**独立服务端程序**。它把 frp 的 frps 服务端封装在内部，
用一套更简单的配置启动，并额外提供带密钥的 HTTP 检测接口。

你只需要在 Linux 服务器（或 Windows）上运行它，然后在客户端的「内网穿透 → 新建自建服务器」里
填写服务器地址、连接端口和密钥即可。之后添加端口时：

- 客户端会先通过检测接口确认服务端在线、密钥正确；
- 指定的远程端口如果已被占用，会直接拒绝添加；
- 远程端口留空时，服务端会在允许范围内随机分配一个**当前可用**的端口；
- 添加后 frpc 实际连接 frps 再校验一次，失败会自动回滚，不会留下半成品配置。

## 一、快速开始（Linux）

```bash
# 1. 上传二进制到服务器
scp hv-tunnelserver-linux-amd64 root@your-server:/opt/hv-tunnelserver/hv-tunnelserver
ssh root@your-server
chmod +x /opt/hv-tunnelserver/hv-tunnelserver

# 2. 第一次运行，自动生成 hvfrps.toml 和随机密钥
/opt/hv-tunnelserver/hv-tunnelserver

# 3. 按提示在云安全组 / 防火墙放行：
#    - 连接端口（默认 7000）
#    - 检测端口（默认 7001）
#    - 允许分配的端口范围（默认 20000-30000）
```

程序会在同目录生成 `hvfrps.toml`，启动时会打印连接地址、检测端口、允许端口范围和密钥。
客户端填写：

- 服务器地址：你的公网 IP 或域名
- 连接端口：7000（或你修改后的值）
- 检测端口：7001（默认是连接端口 +1）
- 密钥：启动时打印的 token

## 二、长期运行（systemd）

```ini
# /etc/systemd/system/hv-tunnelserver.service
[Unit]
Description=HyperV Tunnel Server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=/opt/hv-tunnelserver
ExecStart=/opt/hv-tunnelserver/hv-tunnelserver -config /opt/hv-tunnelserver/hvfrps.toml
Restart=always
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
systemctl enable --now hv-tunnelserver
journalctl -u hv-tunnelserver -f
```

## 三、配置说明

```toml
bindAddr = "0.0.0.0"     # 监听地址
bindPort = 7000          # frpc 连接端口
apiAddr = "0.0.0.0"      # 检测接口监听地址
apiPort = 7001           # 检测接口端口，客户端默认使用 bindPort+1
token = "随机密钥"        # 客户端密钥，请妥善保管
allowPorts = "20000-30000" # 允许分配的远程 TCP 端口范围
logLevel = "info"        # trace/debug/info/warn/error
```

### 命令行参数

```bash
hv-tunnelserver -config ./hvfrps.toml \
  -bind-port 7000 \
  -api-port 7001 \
  -allow-ports 20000-30000 \
  -token your-secret

hv-tunnelserver -init          # 只生成配置文件并退出
hv-tunnelserver -print-config  # 打印当前生效配置（含密钥）
hv-tunnelserver -version       # 打印版本
```

> `-bind-port` 会同时把检测端口调整为 `bind-port+1`，除非显式指定 `-api-port`。

> 服务端与桌面客户端使用同一套 frp 版本，固定端口和随机端口映射均已实际测试。
> 如果客户端“检测服务器”提示密钥错误，请用 `-print-config` 核对 `token`，并确认客户端填写的是同一个值。

## 四、检测接口

接口都需要请求头 `X-Tunnel-Token: <token>`（`/healthz` 除外）：

| 接口 | 说明 |
| --- | --- |
| `GET /healthz` | 无需密钥，检测端口是否开放 |
| `GET /api/v1/info` | 服务端版本、连接端口、检测端口、允许端口范围 |
| `GET /api/v1/ports/check?port=20363` | 检查远程端口是否可用 |
| `GET /api/v1/ports/random` | 在允许范围内随机分配一个可用端口 |

## 五、构建

```bash
# Linux / macOS
./tunnelserver/build.sh

# Windows PowerShell
.\tunnelserver\build.ps1
```

输出在 `dist/tunnelserver/`，包含 Linux amd64/arm64 与 Windows amd64/arm64。
