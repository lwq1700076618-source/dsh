# phone-control（手机控制模块）v2.0.1

在电脑上通过命令行 / 聊天控制手机：设闹钟、导航、开 App、点按、输入、截屏、UI 自动化、执行 shell。

**v2.0.0 起手机端改为独立的 Go 静态二进制，内置在 KernelSU 模块里，不再依赖 Termux。** 详细原理见 [`../docs/手机控制模块.md`](../docs/手机控制模块.md)。

## 文件用途

| 路径 | 用途 |
|---|---|
| `agent/` | 手机端 Go 源码（单二进制、无第三方依赖），构建说明见 `agent/README.md` |
| `modules/dsh-phone-agent-v2.0.1.zip` | **KernelSU 模块**：含静态二进制、开机 service、守护/兜底脚本、配置 |
| `pc/phone.mjs` | **电脑端 CLI**：签名 → ntfy 下发 → 等回执，支持 ping / shell / root / 闹钟 / 导航 / 打开 App / 点按 / 滑动 / 截屏 / 通知 / 亮度 / Wi-Fi / 蓝牙 / 勿扰 / 飞行模式等 |
| `pc/phone-ui.mjs` | **电脑端 UI 自动化**：调用手机侧 `ui_dump`，解析 XML，按文字找控件坐标并点击 |

## 安装

1. **配置**：解压模块 zip，编辑 `config.json`，把 `topic` / `key` 换成自己的值（与电脑端 `topic.txt` / `hmac.key` 一致）。  
   也可以先安装再改手机上的 `/data/adb/modules/dsh-phone-agent/config.json`，然后重启。
2. **手机**：KernelSU 管理器 → 模块 → 从本地安装 `dsh-phone-agent-v2.0.1.zip` → 重启。  
   不需要 Termux，不需要在 Termux/MT 里敲命令。
3. **电脑**：在 `pc/` 同级准备 `topic.txt` 与 `hmac.key`（不要提交到仓库）。
4. **验证**：

```bash
node phone.mjs ping
# 返回 pong HH:MM:SS 即通
```

> 仓库里的 zip 只含占位符配置；真实 topic/key 不会入库。

## 工作方式（v2）

- KernelSU 的 `service.sh` 等 `sys.boot_completed` 后启动 `/data/adb/modules/dsh-phone-agent/bin/dsh-agent`（root）。
- 二进制直接读 ntfy：`<topic>-cmd` 收指令、`<topic>-res` 回执，HMAC-SHA256 + 300 秒时间窗校验。
- **不读 Termux 数据**：模块文件在 `/data/adb`，未解锁也能跑；不再有 FBE 解锁/ Termux 生命周期问题。
- **KernelSU 会把文件权限落成 644**：`service.sh` 每次启动自动 `chmod 755 bin/dsh-agent`，不会再出现 `binary missing`。
- **单实例**：二进制用 `flock` 锁，进程死了锁自动释放，不会像旧 PID 锁那样被复用误判。
- **断线重连**：SSE 连接断开/超时自动重连；回执失败重试 3 次；同一指令 ID 去重（持久化在 `/data/local/tmp/dsh-agent.seen`）。
- **DNS**：优先 AliDNS DoH（直连 223.5.5.5 / 223.6.6.6，证书用内嵌 CA 校验），失败回退系统 DNS / 系统 ping；不依赖 `/etc/resolv.conf`。
- **日志**：
  - `/data/local/tmp/dsh-agent.log`（agent，超过 1MB 自动清空）
  - `/data/local/tmp/dsh-phone-agent-watchdog.log`（service 启停/兜底：`watchdog start`、`boot completed`、`started agent` 等）

## 示例

```bash
# 设闹钟
node phone.mjs alarm hour=7 minute=20 label="高数 博学楼101"

# 导航到某地
node phone.mjs nav q="青岛大学浮山校区"

# 打开微信 / 点按 / 输入
node phone.mjs open pkg=com.tencent.mm
node phone.mjs tap x=540 y=1200
node phone.mjs text text="hello"

# shell / root（v2 的 agent 本身以 root 跑）
node phone.mjs shell cmd="echo hello"
node phone.mjs root cmd="id"

# UI 自动化
node phone-ui.mjs
node phone-ui.mjs --tap 首页
```

## 安全

- 手机端只认签名正确的指令：`sha256(base64(payload) + KEY)`，密钥只在两端保存，不走网络。
- 指令带时间戳，超过 300 秒拒绝；同一 ID 只执行一次。
- 单实例锁（flock）避免多个 agent 同时响应；看门狗只做进程守护。
- `shell` / `root` 等同于远程 root，topic 泄露需立刻换 topic + 密钥并重新打包模块。

## 从 v1（Termux 版）升级

v1 的 `phone/dsh-agent.sh` 和 `v1.1.0` 模块已移除。它的问题：

1. 开机未解锁时 `/data/data/com.termux` 是 FBE 加密数据，旧服务等 10 秒就退出，之后再也起不来。
2. 单实例锁只看 `kill -0`（PID 存活）和任意 `service.sh`：PID 被别的进程复用后，新 agent 会误以为已有实例而退出（实测日志里 1115 次 `已有实例在跑`），看门狗也可能被别的模块 service 挡住。
3. 依赖 Termux 的 root 权限/后台存活/curl 库，极不稳定。

v2 用模块自带二进制一次性解决。旧 Termux 脚本和 home 目录下的私人配置可以保留/删除，v2 都不会再碰它。

## 开发/构建

见 [`agent/README.md`](agent/README.md)（Go 1.22+，无第三方依赖，`CGO_ENABLED=0 GOOS=linux GOARCH=arm64`）。
