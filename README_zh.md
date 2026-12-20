# NekoBox (`warmpain9/nekobox`)

<p align="center">
  <a href="README.md">English</a> | <a href="README_ru.md">Русский</a> | <b>简体中文</b>
</p>

<p align="center">
  <a href="https://github.com/warmpain9/nekobox/releases"><img alt="GitHub Release" src="https://img.shields.io/github/v/release/warmpain9/nekobox?display_name=release&style=flat&logo=github"></a>
  <a href="https://github.com/warmpain9/nekobox/releases"><img alt="GitHub Downloads" src="https://img.shields.io/github/downloads/warmpain9/nekobox/total?style=flat"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/warmpain9/nekobox?style=flat"></a>
</p>

基于 [qr243vbi/nekobox](https://github.com/qr243vbi/nekobox) 稳定版 `5.11.28.3` 构建的加固桌面代理客户端，内置 **[sing-box v1.14.10-extended](https://github.com/shtorm-7/sing-box-extended)**（`Go 1.26.4`）与 **Qt 6** 界面。

开箱支持 **Windows x64**、**Linux x64** 与 **Linux ARM64**。

---

## 主要改进

- **内核升级（`sing-box v1.14.10-extended` / `Go 1.26.4`）：** 完整适配 `sing-box 1.14` 配置规范（DNS 规则、`sniff`、`resolve`、`domain_resolver`，无需开启 `clash_api` 即可使用流量统计 `TrafficCounters` 与连接列表）。
- **安全加固：**
  - 限制 Windows 命名管道 ACL（仅允许 `SYSTEM`、`Administrators` 和当前用户），为计划任务提权（`-save`）引入严格的 JSON 参数校验，并限制 `-redirect-output`/`-redirect-error` 仅指向受信任管道。
  - 限制高权限下的 `ExtraProcess` 目录范围，禁止启动自身核心/更新程序，并校验 `extra.conf` 符号链接。
  - 为订阅 QuickJS 脚本启用沙箱隔离，阻止从不可信订阅/分享链接导入本地路径（`SSH` / `Tor`），防护路径穿越、限制下载大小并强制校验 SSL 证书。
  - 加固 Linux 提权流程（`elevated_resolvctl` 使用绝对路径 `execve`、`pkexec` 环境变量白名单、支持 AppImage 提权以及 `0660` UDS 权限）。
- **网络与 TUN 修复：**
  - 通过 `predefined NOERROR` 严格生效 `ipv4_only` / `ipv6_only` DNS 策略，并将 `rule_set` 与域名匹配拆分为独立规则。
  - 在 `Direct DNS = ipv4_only` 时，对 `TUN -> Direct`（`process_path`）直连应用的 IPv6 连接自动快速 `reject`，避免系统报错，同时保留代理出站的 IPv6 能力。
  - 自动规范化 Windows 下 `process_path` 的反斜杠（`\`）路径，修复路由配置保存问题。
- **内置更新：** 直接从 `warmpain9/nekobox` Releases 检查与下载更新。

---

## 下载与安装

前往 **[GitHub Releases](https://github.com/warmpain9/nekobox/releases)** 下载最新版本：

| 平台 | 架构 | 安装包格式 |
| :--- | :--- | :--- |
| **Windows** | `x86_64` | `.zip`（便携版）、`-installer.exe` |
| **Linux** | `x86_64` | `.AppImage`、`.tar.gz` |
| **Linux** | `aarch64` (`arm64`) | `.AppImage`、`.tar.gz` |

**便携模式：** 在 `nekobox.exe` / `nekobox` 同目录下创建空文件夹 `config`（或空文件 `portable.txt`），即可将所有配置保存在程序目录内。

**命令行模式：** `nekobox_core` 内置 `sing-box` CLI：
```bash
nekobox_core sing-box --help
```

---

## 支持协议

`VLESS (XHTTP, Reality, Vision)` · `Hysteria 2` · `Hysteria 1` · `VMess` · `Trojan` · `Shadowsocks` · `TUIC` · `AnyTLS` · `ShadowTLS` · `Naive` · `WireGuard` · `AmneziaWG` · `Tailscale` · `Mieru` · `Juicity` · `TrustTunnel` · `SSH` · `Tor` · `Snell` · `SOCKS` · `HTTP(S)` · `自定义出站 / 配置` · `Extra Core` · `链式代理`

---

## 致谢与许可证

- 由 [warmpain9](https://github.com/warmpain9) 维护，**Google Antigravity** 协助开发
- 基于 [qr243vbi/nekobox](https://github.com/qr243vbi/nekobox)（`5.11.28.3`）与 [MatsuriDayo/nekoray](https://github.com/MatsuriDayo/nekoray)
- 核心来自 [SagerNet/sing-box](https://github.com/SagerNet/sing-box) 与 [shtorm-7/sing-box-extended](https://github.com/shtorm-7/sing-box-extended)
- 基于 [GNU General Public License v3.0](LICENSE) 开源
