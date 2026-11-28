<div align="center">

<img src="assets/icon-1024.png" alt="Flint" width="128" height="128">

# Flint

**Нативный десктопный прокси-клиент для macOS и Windows на ядре mihomo.**

[English](README.md) · **Русский**

<p>
  <a href="https://github.com/oviron/flint/releases/latest"><img src="https://img.shields.io/github/v/release/oviron/flint?style=flat-square&color=FF6B00&logo=github" alt="Последний релиз"></a>
  <a href="https://github.com/oviron/flint/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/oviron/flint/ci.yml?branch=main&style=flat-square&logo=githubactions&logoColor=white&label=CI" alt="Статус CI"></a>
  <a href="https://github.com/oviron/flint/releases/latest"><img src="https://img.shields.io/badge/platforms-macOS%2015%2B%20%7C%20Windows%2010%2B-162B3D?style=flat-square" alt="Платформы"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/oviron/flint?style=flat-square&color=2B6CB0" alt="Лицензия GPL-3.0"></a>
</p>

<p>
  <a href="#возможности">Возможности</a> ·
  <a href="#скриншоты">Скриншоты</a> ·
  <a href="#установка">Установка</a> ·
  <a href="#обновления-и-проверка-подлинности">Проверка</a> ·
  <a href="#как-это-устроено">Архитектура</a> ·
  <a href="#сборка-из-исходников">Сборка</a> ·
  <a href="https://github.com/oviron/flint-android/blob/main/README.ru.md">Android-версия</a>
</p>

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/macos-servers-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/macos-servers-light.png">
  <img src="docs/screenshots/macos-servers-dark.png" alt="Flint — список серверов на macOS" width="840">
</picture>

</div>

---

Flint объединяет общий Go-движок и нативный интерфейс под каждую систему — **AppKit** на macOS и **WPF** (.NET Framework 4.8) на Windows. Без Electron, WebView и встроенных рантаймов: при закрытии окно освобождает память, а клиент остаётся в строке меню или системном трее.

Внутри работает слой `compat` ядра [oviron/mihomo](https://github.com/oviron/mihomo) — то же ядро доступно и в Android-приложении [oviron/flint-android](https://github.com/oviron/flint-android). Поддержка Linux в планах.

## Возможности

- **Строгий импорт без скрытых потерь:** поддерживает ссылки (`VLESS`, `Hysteria2`, `TUIC`, `Trojan`, `Shadowsocks`, `VMess`), base64-подписки, Xray JSON, конфиги Clash YAML, записи Throne и QR-коды. Если в записи попадётся неизвестное поле, Flint отклонит её и укажет название поля — вместо того чтобы тихо подключиться без важной настройки.
- **Три режима работы:**
  - **Только порт** *(по умолчанию)* — локальный HTTP/SOCKS5-порт (`127.0.0.1:7890`), настройки системы не меняются.
  - **Системный прокси** — локальный порт плюс автоматическое переключение системного прокси с возвратом прежних настроек при выключении.
  - **TUN** — туннель для всего компьютера с опциональной защитой от утечек (`pf` на macOS, WFP на Windows): блокирует трафик мимо туннеля (включая IPv6) даже при падении ядра.
- **Политики маршрутизации и редактор:** встроенные режимы (*Россия напрямую*, *Локальные адреса напрямую*, *Всё через сервер*) и свои политики на базе списков доменов, наборов GeoSite/GeoIP и правил mihomo.
- **Реальная задержка и точка выхода:** замер отклика по прогретому соединению, определение страны и IP выхода каждого сервера, график скорости в реальном времени, список открытых соединений с возможностью закрыть любое вручную.
- **Подписки и резервные копии:** автообновление подписок с отображением квоты трафика (`Subscription-Userinfo`) и полные JSON-бэкапы с правами `0600`.
- **Удобство на каждый день:** быстрая панель в строке меню / трее, глобальное сочетание клавиш, запуск при входе, доступ из локальной сети с опциональной авторизацией, русский и английский интерфейсы, а также пасхалка — иконка **«Капитан Флинт»** в настройках.

## Скриншоты

<div align="center">
<table>
  <tr>
    <td align="center" width="50%">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/macos-routing-dark.png">
        <source media="(prefers-color-scheme: light)" srcset="docs/screenshots/macos-routing-light.png">
        <img src="docs/screenshots/macos-routing-dark.png" alt="Политики маршрутизации" width="420">
      </picture>
      <br><sub><b>Маршрутизация</b> — встроенные и свои политики</sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/macos-connections-dark.png" alt="Открытые соединения" width="420">
      <br><sub><b>Соединения</b> — правила, трафик и закрытие сессий</sub>
    </td>
  </tr>
</table>
</div>

## Установка

Скачайте нужную сборку в [последнем релизе на GitHub](https://github.com/oviron/flint/releases/latest).

| Платформа | Файл | Требования и примечания |
| :--- | :--- | :--- |
| **macOS** *(Apple Silicon)* | `Flint-<version>-macos-arm64.dmg` / `.zip` | macOS 15+. Перетащите `Flint.app` в «Программы». |
| **Windows** *(установщик)* | `Flint-<version>-windows-<x64\|arm64>-setup.exe` | Windows 10 2004+. Ставится для текущего пользователя без прав администратора. |
| **Windows** *(портативная)* | `Flint-<version>-windows-<x64\|arm64>-portable.zip` | Распакуйте куда угодно; настройки лежат в папке `data\` рядом с `Flint.exe`. |

<details>
<summary><b>Первый запуск на macOS и Windows (неподписанные сборки)</b></summary>

- **macOS:** приложение пока без нотаризации Apple. При первом запуске откройте его, затем перейдите в **Системные настройки → Конфиденциальность и безопасность → Всё равно открыть**, либо снимите карантин в терминале:
  ```sh
  xattr -dr com.apple.quarantine /Applications/Flint.app
  ```
- **Windows:** при первом запуске может сработать SmartScreen. Нажмите **Подробнее → Выполнить в любом случае**.

</details>

<details>
<summary><b>Портативный режим и удаление системного помощника TUN</b></summary>

- **Портативный режим (Windows):** файл `portable` рядом с `Flint.exe` переносит хранилище в папку `data\` рядом с программой (удобно для флешки). Внутри лежат ключи серверов — храните папку в безопасном месте. Одновременно работает только один экземпляр Flint.
- **Удаление помощника TUN:** если вы включали TUN, в системе установлен привилегированный помощник — он не удаляется вместе с приложением. Перед удалением Flint (или перед тем как забрать флешку с чужого ПК) отключите соединение и нажмите **Настройки → Системный помощник → Удалить**, либо выполните команду:
  ```sh
  # macOS
  sudo /Applications/Flint.app/Contents/MacOS/flintctl helper uninstall
  ```
  ```powershell
  # Windows (PowerShell от имени администратора, из папки приложения)
  .\flintctl.exe helper uninstall
  ```

</details>

## Обновления и проверка подлинности

Flint проверяет новые релизы на GitHub раз в сутки (отключается в настройках). Установленные копии на macOS и Windows сами скачивают, проверяют и ставят обновление; портативная копия открывает страницу релиза.

Обновление предлагается и устанавливается только если:
1. Файл `SHA256SUMS.sig` проходит проверку по встроенному в приложение публичному ключу **Ed25519**.
2. Контрольная сумма SHA-256 скачанного архива совпадает с записью в подписанном `SHA256SUMS`.

Для всех файлов релиза также публикуются **SLSA-аттестации GitHub**, подтверждающие сборку из конкретного тега и workflow:

```sh
shasum -a 256 -c SHA256SUMS --ignore-missing
gh attestation verify Flint-<version>-macos-arm64.dmg -R oviron/flint
```

Если к релизу приложен `SHA256SUMS.asc`, его подпись проверяется ключом GPG `1139 C91B 6525 883E 6783 DCF0 4A94 DA48 8A4C 5033`:

```sh
gpg --verify SHA256SUMS.asc SHA256SUMS
```

## Как это устроено

- **Минимум прав по умолчанию:** режимы *Только порт* и *Системный прокси* запускают ядро mihomo дочерним процессом от вашего пользователя. Выход из Flint сразу останавливает соединение.
- **Привилегированный помощник только для TUN:** права администратора запрашиваются один раз при первом включении TUN (`launchd`-демон на macOS, служба Windows на Windows). Помощник не принимает сырой YAML из UI — он проверяет типизированные структуры серверов и правил и сам компилирует конфиг для ядра.
- **Встроенный CLI:** утилита `flintctl` позволяет импортировать серверы, управлять политиками, замерять задержку и включать TUN из терминала. Запустите `flintctl` без аргументов для справки.

## Сборка из исходников

<details>
<summary><b>Инструкции для macOS, Windows и выпуска релизов</b></summary>

**macOS** (Go + Xcode Command Line Tools):

```sh
make check   # gofmt, go vet, go test
make app     # собирает dist/Flint.app с ad-hoc подписью
```

**Windows** (Go + .NET SDK):

```powershell
windows\build.ps1   # собирает дистрибутив в dist\windows\Flint
```

Подробности структуры, ограничений и проверок — в [AGENTS.md](AGENTS.md).

**Выпуск релиза:** добавьте описание версии в [CHANGELOG.md](CHANGELOG.md), поставьте тег `vX.Y.Z` и отправьте его (workflow `release.yml` соберёт все платформы и создаст аттестации), затем подпишите `SHA256SUMS` на Mac с ключом в Keychain:

```sh
git tag -a v0.1.0 -m v0.1.0 && git push origin v0.1.0
make sign-release TAG=v0.1.0
```

</details>

## Экосистема Flint

Flint устроен как набор небольших независимых репозиториев. Приложения и Android JNI-библиотека — самостоятельные проекты, а форки `mihomo` и `utls` — **временные наборы патчей**, которые существуют только пока апстрим отстаёт по конкретным актуальным фичам (свежие TLS-отпечатки браузеров и совместимость с Xray-core 26.11.9); по мере принятия изменений в апстриме патчи убираются.

```mermaid
flowchart LR
  FD["<b>oviron/flint</b><br/>macOS · Windows"] --> MH
  FA["<b>oviron/flint-android</b><br/>Android-клиент"] --> LM["<b>oviron/libmihomo-android</b><br/>Android JNI .aar"]
  LM -. "стабильные: апстрим" .-> UP["MetaCubeX/mihomo"]
  LM -. "сборки compat/full" .-> MH["<b>oviron/mihomo</b><br/>временные патчи"]
  MH --> UT["<b>oviron/utls</b><br/>временные патчи"]
  MH -. "ребейз на теги" .-> UP
```

| Репозиторий | Роль | Статус |
| :--- | :--- | :--- |
| **[oviron/flint](https://github.com/oviron/flint/blob/main/README.ru.md)** | Нативный десктопный клиент (macOS AppKit, Windows WPF) | Самостоятельный продукт |
| **[oviron/flint-android](https://github.com/oviron/flint-android/blob/main/README.ru.md)** | Android-клиент (Flutter + Kotlin Material 3) | Самостоятельный продукт |
| **[oviron/libmihomo-android](https://github.com/oviron/libmihomo-android/blob/main/README.ru.md)** | Отдельная Android JNI-библиотека `.aar` поверх mihomo | Самостоятельная библиотека |
| **[oviron/mihomo](https://github.com/oviron/mihomo/blob/compat/README.ru.md)** | Слои патчей поверх `MetaCubeX/mihomo` (`utls` / `compat` / `full`) | Временный форк до апстрима |
| **[oviron/utls](https://github.com/oviron/utls/blob/oviron/README.ru.md)** | Firefox 158, Chrome 155, фикс P-256 key share и zstd CVE | Временный форк до апстрима |

## Лицензия и благодарности

Распространяется под лицензией **GNU General Public License v3.0**. См. [LICENSE](LICENSE).

- [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo) — ядро прокси (GPL-3.0).
- [WireGuard for Windows](https://git.zx2c4.com/wireguard-windows) — работа с фильтрами WFP в `internal/wfp` (MIT).
