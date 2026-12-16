# dsh

自建模块的源码、文档与安装包：

| 模块 | 作用 | 入口 |
|---|---|---|
| **手机控制模块**（phone-control） | 在电脑上通过聊天/命令行控制手机：设闹钟、导航、开 App、点按、输入、截屏、执行 shell；v2 内置静态二进制，不依赖 Termux | [`phone-control/README.md`](phone-control/README.md) |
| **开机动画模块**（bootanimation） | 用 KernelSU 模块替换 ColorOS 开机动画，支持全屏自定义视频 | [`bootanimation/README.md`](bootanimation/README.md) |
| **AOSP 安装器**（aosp_packageinstaller） | 用 AOSP 15.1.1 安装器替换 ColorOS 15 自带安装器；修复旧模块无限重试/不生效 | [`aosp_packageinstaller/README.md`](aosp_packageinstaller/README.md) |
| **SurfCore 安装包**（surfcore） | 本机 0.8.9 本地版安装包（含源码与安装脚本），可直接发给朋友安装 | [`surfcore/README.md`](surfcore/README.md) |

详细原理与实现见 [`docs/`](docs/)：

- [手机控制模块说明](docs/手机控制模块.md)
- [开机动画模块说明](docs/开机动画模块.md)

## 目录结构

```
dsh/
├─ docs/
│  ├─ 手机控制模块.md        架构、协议、安装、指令表、安全设计、踩坑记录
│  └─ 开机动画模块.md        格式解析、挂载原理、构建流程、踩坑记录
├─ phone-control/
│  ├─ README.md              文件用途表
│  ├─ agent/                 手机端 Go 源码（静态二进制，无第三方依赖）
│  ├─ pc/
│  │  ├─ phone.mjs           电脑端 CLI：签名 → ntfy 下发 → 等回执
│  │  └─ phone-ui.mjs        电脑端 UI 自动化：解析 uiautomator XML 后按文字点击
│  └─ modules/
│     └─ dsh-phone-agent-v2.0.1.zip   KernelSU 模块：内置静态二进制，开机自启
├─ aosp_packageinstaller/
│  ├─ README.md                      问题分析、安装与回滚
│  ├─ aosp_packageinstaller-v3-20261216.zip
│  └─ SHA256SUMS.txt
├─ surfcore/
│  ├─ README.md                        安装说明
│  ├─ surfcore-install-kit-v0.8.9-local-20261216.zip
│  └─ SHA256SUMS.txt                   校验值
└─ bootanimation/
   ├─ README.md              文件用途表
   ├─ bootanimation.zip      最终动画包（ColorOS 私有格式）
   ├─ desc.txt               动画描述文件（g/p 行）
   └─ module/
      ├─ module.prop         KernelSU 模块信息
      └─ post-fs-data.sh     开机后台 bind mount 替换系统动画
```

## 快速开始

### 手机控制

```bash
cd phone-control/pc
node phone.mjs alarm hour=7 minute=20 label="高数 博学楼101"
```

前置：手机装好 KernelSU 模块（见 `phone-control/README.md`；**v2 起不再需要 Termux**），电脑端准备好 `topic.txt` 与 `hmac.key`（**不入库**）。模块里的 `config.json` 也要填同一组 topic/key。

### 开机动画

把 `bootanimation/` 打包成 KernelSU 模块刷入，重启即可（见 `bootanimation/README.md`）。

### AOSP 安装器

在 KernelSU 里刷入 [`aosp_packageinstaller/aosp_packageinstaller-v3-20261216.zip`](aosp_packageinstaller/aosp_packageinstaller-v3-20261216.zip)，重启即可；详见 [`aosp_packageinstaller/README.md`](aosp_packageinstaller/README.md)。

### SurfCore 安装包

见 [`surfcore/README.md`](surfcore/README.md)：解压后双击 `2-安装.bat`。

## 安全说明

- 仓库内所有密钥、ntfy topic 均已替换为占位符（`<YOUR_NTFY_TOPIC>` / `<YOUR_HMAC_KEY>`），真实值只存在本机；v2 模块 zip 里的 `config.json` 同样只是占位符。
- 手机端执行器校验 `sha256(payload + KEY)`，签名不符直接丢弃；时间戳超过 300 秒视为过期；同一指令 ID 只执行一次。
- 手机端以 root 运行，`shell` / `root` 等同于远程 root；topic/密钥泄露后要立刻更换并重新打包模块。

## 环境

- 电脑：Windows + Node.js ≥ 22
- 手机：Android（ColorOS / OxygenOS 系），已 root（KernelSU）
- v2 模块自带静态二进制，不再需要 Termux；旧版 v1 的 Termux 脚本已移除
