# NekoBox (`warmpain9/nekobox`)

<p align="center">
  <b>English</b> | <a href="README_ru.md">Русский</a> | <a href="README_zh.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/warmpain9/nekobox/releases"><img alt="GitHub Release" src="https://img.shields.io/github/v/release/warmpain9/nekobox?display_name=release&style=flat&logo=github"></a>
  <a href="https://github.com/warmpain9/nekobox/releases"><img alt="GitHub Downloads" src="https://img.shields.io/github/downloads/warmpain9/nekobox/total?style=flat"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/warmpain9/nekobox?style=flat"></a>
</p>

A hardened, stability-focused desktop proxy client forked from [qr243vbi/nekobox](https://github.com/qr243vbi/nekobox) (`5.11.28.3` stable base), powered by **[sing-box v1.14.10-extended](https://github.com/shtorm-7/sing-box-extended)** (`Go 1.26.4`) and **Qt 6**.

Supports **Windows x64**, **Linux x64**, and **Linux ARM64** out of the box.

---

## Key Improvements

- **Updated Core (`sing-box v1.14.10-extended` / `Go 1.26.4`):** Full compatibility with the `sing-box 1.14` config schema (DNS rules, `sniff`, `resolve`, `domain_resolver`, and persistent per-outbound `TrafficCounters` without requiring `clash_api`).
- **Security Hardening:**
  - Restricted Windows named pipe ACLs (`SYSTEM`, `Administrators`, current user), strict JSON argument validation for Task Scheduler elevation (`-save`), and trusted pipe verification for `-redirect-output`/`-redirect-error`.
  - Elevated `ExtraProcess` directory containment, disallowed core/updater self-execution, and `extra.conf` symlink checks.
  - Sandboxed QuickJS execution for subscription scripts, blocked local path imports (`SSH` / `Tor`) from untrusted links/subscriptions, path traversal checks, download size limits, and SSL verification in asset downloads.
  - Hardened Linux elevation (`execve` with absolute `resolvectl` path, sanitized `pkexec` environment, AppImage elevation support, and `0660` UDS permissions).
- **Networking & TUN Fixes:**
  - Enforced `ipv4_only` / `ipv6_only` DNS strategies via `predefined NOERROR` rules and separated `rule_set` vs domain matchers.
  - Smart IPv6 rejection for `TUN -> Direct` (`process_path`) apps when `direct_dns_strategy` is `ipv4_only` — eliminates OS IPv6 dial errors while keeping IPv6 working through proxy outbounds.
  - Proper Windows backslash (`\`) normalization in `process_path` split-tunnel rules and reliable route profile saving.
- **Built-in Updater:** Checks and downloads updates directly from `warmpain9/nekobox` releases.

---

## Download & Installation

Download the latest build from **[GitHub Releases](https://github.com/warmpain9/nekobox/releases)**:

| Platform | Architecture | Packages |
| :--- | :--- | :--- |
| **Windows** | `x86_64` | `.zip` (Portable), `-installer.exe` |
| **Linux** | `x86_64` | `.AppImage`, `.tar.gz` |
| **Linux** | `aarch64` (`arm64`) | `.AppImage`, `.tar.gz` |

**Portable mode:** Create an empty `config` folder (or a `portable.txt` file) next to `nekobox.exe` / `nekobox` to keep all settings and data in the application directory.

**CLI mode:** `sing-box` CLI is bundled inside `nekobox_core`:
```bash
nekobox_core sing-box --help
```

---

## Supported Protocols

`VLESS (XHTTP, Reality, Vision)` · `Hysteria 2` · `Hysteria 1` · `VMess` · `Trojan` · `Shadowsocks` · `TUIC` · `AnyTLS` · `ShadowTLS` · `Naive` · `WireGuard` · `AmneziaWG` · `Tailscale` · `Mieru` · `Juicity` · `TrustTunnel` · `SSH` · `Tor` · `Snell` · `SOCKS` · `HTTP(S)` · `Custom Outbound / Config` · `Extra Core` · `Outbound Chains`

---

## Credits & License

- Maintained by [warmpain9](https://github.com/warmpain9) with assistance from **Google Antigravity**
- Based on [qr243vbi/nekobox](https://github.com/qr243vbi/nekobox) (`5.11.28.3`) and [MatsuriDayo/nekoray](https://github.com/MatsuriDayo/nekoray)
- Core powered by [SagerNet/sing-box](https://github.com/SagerNet/sing-box) & [shtorm-7/sing-box-extended](https://github.com/shtorm-7/sing-box-extended)
- Licensed under the [GNU General Public License v3.0](LICENSE)
