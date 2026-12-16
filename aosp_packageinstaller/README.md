# AOSP 安装器模块（aosp_packageinstaller）

在 ColorOS 15（Android 15，OnePlus/OPPO，KernelSU）上，用 AOSP PackageInstaller 15.1.1 替换系统自带的 `com.android.packageinstaller`（`/system_ext/priv-app/OppoPackageInstaller`）。

## 为什么旧版不生效

旧版模块（HexIn v2）在 `service.sh` 里等开机完成后**无限循环**执行：

```sh
pm install /data/local/tmp/15.apk
```

但：

- 自带安装器 `com.android.packageinstaller` 版本是 `15000014`（15.0.14），且是 system app；
- `15.apk` 是 LineageOS 签名的 AOSP 15 安装器，`versionCode=35`；
- `pm install` 报 `INSTALL_FAILED_VERSION_DOWNGRADE`；即使加 `-d` 也会报：
  `System app: com.android.packageinstaller cannot be downgraded to older than its preloaded version on the system image`；
- 安装器签名也与 OPPO 出厂签名不同，靠 `pm install` 替换本来就走不通；
- 模块每 10 秒重试一次，而且当时有两个 `service.sh` 循环同时在跑：日志滚到 22 MB、105872 次失败、0 次成功。

## 修复方式

不再用 `pm install`，改成和成熟 ColorOS 安装器模块相同的 **systemless 覆盖**：

- 模块内提供 `system/priv-app/packageInstaller/PackageInstaller.apk`
  - 包名同为 `com.android.packageinstaller`
  - AOSP 测试签名，`versionCode=15100001`、`versionName=15.1.1`（高于自带 `15000014`）
  - PackageManager 扫描时选中高版本，系统安装器变为 AOSP 版，无需降级/卸载
- 删除了原来的 `service.sh` 无限循环和 `15.apk`，不再有后台重试与日志暴涨
- 保留原模块 id/name（`aosp_packageinstaller` / `aosp安装器`），可直接升级替换旧模块

APK 来源：AOSP PackageInstaller 的 ColorOS 15 适配版（大侠阿木 Magisk 模块目录 `AOSP Install Package For ColorOS 15.0_15.0.1`，作者 酷安@天伞桜），仅重打包模块结构与修复脚本。APK 版权归 AOSP/原作者；系统安装器签名会与出厂不同，首次切换时签名变化属预期。

## 实测

环境：OnePlus _PKR110，ColorOS 15.0.14 / Android 15，KernelSU。

```
$ pm path com.android.packageinstaller
package:/system/priv-app/packageInstaller/PackageInstaller.apk
$ dumpsys package com.android.packageinstaller | grep -E 'versionCode=|versionName=|codePath='
    codePath=/system/priv-app/packageInstaller
    versionCode=15100001 minSdk=34 targetSdk=34
    versionName=15.1.1
$ cmd package resolve-activity --brief -a android.intent.action.VIEW -d content://media/external/file/1 -t application/vnd.android.package-archive
com.android.packageinstaller/.InstallStart
```

## 安装

1. KernelSU 管理器 → 模块 → 从本地安装，选 `aosp_packageinstaller-v3-20261216.zip`；
   或 `ksud module install /path/to/aosp_packageinstaller-v3-20261216.zip`
2. 重启手机。
3. 验证：`pm path com.android.packageinstaller` 应显示 `/system/priv-app/packageInstaller/PackageInstaller.apk`；`dumpsys package com.android.packageinstaller | grep versionCode` 应为 `15100001`。
4. 试装一个 APK，应弹出 AOSP 风格的“软件包安装程序”。

如卡开机：第一屏后连续按 3 次音量下键进入 KernelSU 安全模式，停用本模块再重启即可回到原装安装器。

## 回滚

在 KernelSU 里停用或卸载本模块，重启即可恢复 ColorOS 自带安装器（`/system_ext/priv-app/OppoPackageInstaller`）。本模块只做 systemless 覆盖，不改 system/product 分区。

## 文件

| 文件 | 说明 |
|---|---|
| `aosp_packageinstaller-v3-20261216.zip` | KernelSU 模块包 |
| `SHA256SUMS.txt` | 模块包 SHA-256 |

模块内：`module.prop` + `system/priv-app/packageInstaller/PackageInstaller.apk`。
