# dsh-agent（手机端 Go 二进制）

`phone-control` v2 的手机端执行器源码。单文件静态二进制，无第三方依赖，不依赖 Termux。

## 文件

| 文件 | 作用 |
|---|---|
| `main.go` | 配置、HMAC 校验、ntfy SSE 订阅、回执/附件上传、指令去重、flock 单实例 |
| `resolver.go` | Android 友好的 DNS 解析：AliDNS DoH（直连 IP + 内嵌 CA）→ 系统 DNS → `/system/bin/ping` |
| `tools.go` | 所有手机指令（alarm/nav/open/tap/text/key/shot/shell/root/ui_dump/notify/bright/wifi/bt/dnd/airplane/swipe/back/home/recents/camera/call/ping） |
| `logger.go` | 追加日志 + 1MB 轮转 |
| `certs.go` / `cacert.pem` | 内嵌 Mozilla CA，保证 Android 上 TLS 可用（不依赖 `/etc/ssl` 或 Termux） |
| `lock_unix.go` / `lock_other.go` | flock 单实例锁（Windows 构建用 O_EXCL 做本地协议测试） |
| `config.example.json` | 配置模板（占位符） |
| `go.mod` | 模块定义，无外部依赖 |

## 构建

要求 Go 1.22+（本机用 Go 1.27.5 构建并验证）。在源码目录：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -trimpath -ldflags="-s -w" -o dsh-agent .
```

产物 `dsh-agent` 是静态 aarch64 ELF（约 6.7MB），放入模块的 `bin/dsh-agent`。

本地协议测试（Windows/桌面）：

```bash
go build -o dsh-agent-pc.exe .
```

`config.json` 字段（三选二/三可选）：

```json
{
  "topic": "<YOUR_NTFY_TOPIC>",
  "key": "<YOUR_HMAC_KEY>",
  "base_url": "https://ntfy.sh",
  "log_file": "/data/local/tmp/dsh-agent.log",
  "lock_file": "/data/local/tmp/dsh-agent.lock",
  "seen_file": "/data/local/tmp/dsh-agent.seen",
  "shell": "/system/bin/sh",
  "path_env": "/system/bin:/system/xbin:/sbin:/data/adb/ksu/bin"
}
```

模块里默认只放 `topic/key/base_url`，其余用默认值。配置路径：优先环境变量 `DSH_AGENT_CONFIG`；否则在可执行文件的 `../config.json` / 同目录 `config.json`，最后 `/data/adb/modules/dsh-phone-agent/config.json`。

## 协议（与 v1 兼容）

- 电脑端 `phone.mjs`：`POST ntfy/<topic>-cmd`，body 为 `{"p": base64(inner JSON), "sig": sha256hex(p+KEY), "id": ...}`。
- `inner JSON`：`{"id","tool","args","ts"}`。
- 手机端校验 HMAC 与 `ts`（300 秒窗），执行后 `POST ntfy/<topic>-res`，body 为 `ID|结果`。
- 截屏 / UI dump 先 `PUT ntfy/<topic>-res`（`Filename` / `Message: ID|shot` 或 `ID|ui`）上传附件，再发文本结果；`phone-ui.mjs` 从 SSE 的 `attachment.url` 拉 XML。
- 同一 ID 在 `/data/local/tmp/dsh-agent.seen` 去重（保留最近 500 条）。

## 日志与排错

- agent 日志：`/data/local/tmp/dsh-agent.log`
- 启动日志会显示 `starting`、`resolve ntfy.sh -> ... (alidns-doh|system|system-ping)`、`connected to ntfy`、`command ...`、`result ...`。
- 若一直不连：先看是否 `config error` / `signature mismatch` / `doh lookup ... failed`；再确认网络能访问 `ntfy.sh` 或 `223.5.5.5:443`。
- 需要代理/特殊 DNS 时可改 `config.json` 的 `base_url`（当前只用 https）。
