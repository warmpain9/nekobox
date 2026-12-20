# NekoBox (`warmpain9/nekobox`)

<p align="center">
  <a href="README.md">English</a> | <b>Русский</b> | <a href="README_zh.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/warmpain9/nekobox/releases"><img alt="GitHub Release" src="https://img.shields.io/github/v/release/warmpain9/nekobox?display_name=release&style=flat&logo=github"></a>
  <a href="https://github.com/warmpain9/nekobox/releases"><img alt="GitHub Downloads" src="https://img.shields.io/github/downloads/warmpain9/nekobox/total?style=flat"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/warmpain9/nekobox?style=flat"></a>
</p>

Стабильный и защищённый десктопный прокси-клиент — форк [qr243vbi/nekobox](https://github.com/qr243vbi/nekobox) на проверенной базе `5.11.28.3` с обновлённым ядром **[sing-box v1.14.10-extended](https://github.com/shtorm-7/sing-box-extended)** (`Go 1.26.4`) и интерфейсом на **Qt 6**.

Из коробки поддерживаются **Windows x64**, **Linux x64** и **Linux ARM64**.

---

## Ключевые улучшения

- **Актуальное ядро (`sing-box v1.14.10-extended` / `Go 1.26.4`):** полная совместимость со схемой `sing-box 1.14` (правила DNS, `sniff`, `resolve`, `domain_resolver`, встроенный учёт трафика `TrafficCounters` и список подключений без необходимости включать `clash_api`).
- **Усиление безопасности:**
  - жёсткие ACL на именованные пайпы Windows (`SYSTEM`, `Administrators`, текущий пользователь), строгий JSON-валидатор аргументов для планировщика задач (`-save`) и проверка доверенных пайпов для `-redirect-output`/`-redirect-error`;
  - изоляция `ExtraProcess` при запуске с повышенными правами, запрет самозапуска `nekobox_core`/`updater`/`nekobox` и проверка симлинков `extra.conf`;
  - песочница QuickJS для скриптов подписок, блокировка импорта локальных путей (`SSH` / `Tor`) из чужих ссылок и подписок, защита от path traversal, лимиты размера загрузок и обязательная проверка SSL;
  - безопасное повышение прав на Linux (`execve` с абсолютным путём `resolvectl`, белый список окружения `pkexec`, корректная работа AppImage и права `0660` для UDS).
- **Сеть, DNS и TUN:**
  - корректное применение стратегий `ipv4_only` / `ipv6_only` через `predefined NOERROR` и раздельные правила `rule_set` и доменов;
  - «умный IPv6» для приложений из `TUN → Direct` (`process_path`) при `Direct DNS = ipv4_only` — мгновенный `reject` IPv6-попыток без системных ошибок при сохранении работы IPv6 через прокси;
  - нормализация обратных слешей (`\`) в путях `process_path` на Windows и исправленное сохранение профилей маршрутизации.
- **Автообновление:** проверка и загрузка релизов напрямую из `warmpain9/nekobox`.

---

## Скачивание и установка

Готовые сборки доступны в **[GitHub Releases](https://github.com/warmpain9/nekobox/releases)**:

| Платформа | Архитектура | Форматы |
| :--- | :--- | :--- |
| **Windows** | `x86_64` | `.zip` (Portable), `-installer.exe` |
| **Linux** | `x86_64` | `.AppImage`, `.tar.gz` |
| **Linux** | `aarch64` (`arm64`) | `.AppImage`, `.tar.gz` |

**Portable-режим:** создайте пустую папку `config` (или файл `portable.txt`) рядом с `nekobox.exe` / `nekobox`, чтобы все конфиги и базы хранились в папке с программой.

**Режим CLI:** встроенная утилита `sing-box` доступна через `nekobox_core`:
```bash
nekobox_core sing-box --help
```

---

## Поддерживаемые протоколы

`VLESS (XHTTP, Reality, Vision)` · `Hysteria 2` · `Hysteria 1` · `VMess` · `Trojan` · `Shadowsocks` · `TUIC` · `AnyTLS` · `ShadowTLS` · `Naive` · `WireGuard` · `AmneziaWG` · `Tailscale` · `Mieru` · `Juicity` · `TrustTunnel` · `SSH` · `Tor` · `Snell` · `SOCKS` · `HTTP(S)` · `Custom Outbound / Config` · `Extra Core` · `Цепочки (Chains)`

---

## Благодарности и лицензия

- Поддерживается [warmpain9](https://github.com/warmpain9) при участии **Google Antigravity**
- Основано на [qr243vbi/nekobox](https://github.com/qr243vbi/nekobox) (`5.11.28.3`) и [MatsuriDayo/nekoray](https://github.com/MatsuriDayo/nekoray)
- Ядро: [SagerNet/sing-box](https://github.com/SagerNet/sing-box) и [shtorm-7/sing-box-extended](https://github.com/shtorm-7/sing-box-extended)
- Лицензия: [GNU General Public License v3.0](LICENSE)
