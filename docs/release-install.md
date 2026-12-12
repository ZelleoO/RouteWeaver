# Установка и обновление RouteWeaver CLI

## Готовые сборки

Каждый стабильный тег вида `vX.Y.Z` и prerelease-тег вида `vX.Y.Z-rc.N` запускает GitHub Actions workflow, который собирает CLI для следующих платформ. Теги с prerelease suffix публикуются как GitHub Pre-release:

| ОС | Архитектура | Архив |
|---|---|---|
| Linux | amd64 | `.tar.gz` |
| Linux | arm64 | `.tar.gz` |
| Windows | amd64 | `.zip` |
| Windows | arm64 | `.zip` |
| macOS | amd64 (Intel) | `.tar.gz` |
| macOS | arm64 (Apple Silicon) | `.tar.gz` |

Каждый архив содержит бинарный файл RouteWeaver, README, Apache License 2.0, NOTICE, документацию и примеры конфигураций. Релиз также содержит `SHA256SUMS`. CI проверяет сборку для всех шести целевых платформ, структуру архивов и наличие обязательных лицензионных файлов.

До публикации Release workflow собирает архивы и запускает каждый из шести targets на нативном runner (Linux/Windows/macOS, amd64/arm64). Публикация заблокирована, пока все native archive smoke checks не завершатся успешно; Windows job дополнительно проверяет helper executable.

После публикации любого GitHub Release workflow `Published CLI release smoke` автоматически скачивает каждый из шести platform archives на нативной ОС/архитектуре, сверяет SHA-256, проверяет GitHub build provenance attestation, распаковывает архив и запускает `routeweaver version`. Для Windows дополнительно проверяется наличие `routeweaver-update-helper.exe`. Это post-publish smoke test; он не заменяет проверку полного self-update/rollback lifecycle на чистой системе.

Сборки создаются с `CGO_ENABLED=0`, без сторонних runtime-зависимостей. Для генерации и проверки Xray staging дополнительно нужен отдельный бинарный файл Xray-core подходящей версии.

## Linux

### Установка без Go (Ubuntu 24.04 LTS)

Для Linux amd64/arm64 Release workflow публикует отдельный бинарный файл `routeweaver-installer-linux-ARCH`. Перед запуском он проверяется через GitHub build provenance с помощью GitHub CLI. После запуска установщик повторно проверяет provenance и SHA-256 основного CLI-архива.

Сначала установите актуальный GitHub CLI из официального подписанного репозитория GitHub. Не используйте пакет `gh` из Ubuntu Universe: в Ubuntu 24.04 доступна ветка 2.45.x, где нет `gh attestation verify`. Команда появилась в 2.49.0, а версии ниже 2.67.0 имеют известную уязвимость обработки статуса проверки attestation. Требуется GitHub CLI 2.67.0 или новее.

Установка официального репозитория с проверкой опубликованной контрольной суммы keyring:

```bash
set -euo pipefail
if ! command -v wget >/dev/null 2>&1; then
  sudo apt-get update
  sudo apt-get install -y wget
fi
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
wget -qO "$tmp/githubcli-archive-keyring.gpg" https://cli.github.com/packages/githubcli-archive-keyring.gpg
echo "6084d5d7bd8e288441e0e94fc6275570895da18e6751f70f057485dc2d1a811b  $tmp/githubcli-archive-keyring.gpg" | sha256sum --check
sudo install -D -m 0644 "$tmp/githubcli-archive-keyring.gpg" /etc/apt/keyrings/githubcli-archive-keyring.gpg
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" | sudo tee /etc/apt/sources.list.d/github-cli.list >/dev/null
sudo apt-get update
sudo apt-get install -y gh
gh_version="$(gh version | awk 'NR == 1 {print $3}')"
if ! dpkg --compare-versions "$gh_version" ge 2.67.0; then
  echo "GitHub CLI >= 2.67.0 is required; found $gh_version" >&2
  exit 1
fi
```bash
set -euo pipefail
if ! command -v wget >/dev/null 2>&1; then
  sudo apt-get update
  sudo apt-get install -y wget
fi
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
wget -qO "$tmp/githubcli-archive-keyring.gpg" https://cli.github.com/packages/githubcli-archive-keyring.gpg
echo "6084d5d7bd8e288441e0e94fc6275570895da18e6751f70f057485dc2d1a811b  $tmp/githubcli-archive-keyring.gpg" | sha256sum --check
sudo install -D -m 0644 "$tmp/githubcli-archive-keyring.gpg" /etc/apt/keyrings/githubcli-archive-keyring.gpg
echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" | sudo tee /etc/apt/sources.list.d/github-cli.list >/dev/null
sudo apt-get update
sudo apt-get install -y gh
gh_version="$(gh version | awk 'NR == 1 {print $3}')"
if ! dpkg --compare-versions "$gh_version" ge 2.67.0; then
  echo "GitHub CLI >= 2.67.0 is required; found $gh_version" >&2
  exit 1
fi
arch="$(dpkg --print-architecture)"
case "$arch" in
  amd64|arm64) ;;
  *) echo "Unsupported architecture: $arch" >&2; exit 1 ;;
esac
asset="routeweaver-installer-linux-$arch"
gh release download --repo ZelleoO/RouteWeaver --pattern "$asset" --dir "$tmp"
gh attestation verify "$tmp/$asset" --repo ZelleoO/RouteWeaver --signer-workflow ZelleoO/RouteWeaver/.github/workflows/release.yml
sudo "$tmp/$asset" bootstrap
```
Bootstrap устанавливает только RouteWeaver CLI в `/usr/local/bin/routeweaver`. Он не меняет 3x-ui, Xray, VPN, DNS, AdGuard Home, firewall или systemd services. Если целевой бинарный файл уже существует, установка безопасно остановится без перезаписи; для обновления используйте `routeweaver self-update`.

Команда использует последний стабильный Release, не RC prerelease. Чистая Ubuntu VM acceptance и проверка полного install-flow остаются обязательными gates до объявления публичного one-command installer готовым.

### Ручная установка

1. Откройте [страницу Releases](https://github.com/ZelleoO/RouteWeaver/releases).
2. Скачайте архив для своей архитектуры и `SHA256SUMS`.
3. Проверьте контрольную сумму и GitHub provenance attestation до запуска бинарного файла.

Пример для Linux amd64:

```bash
VERSION=v1.0.0
ARCHIVE="routeweaver-${VERSION}-linux-amd64.tar.gz"
grep -F "  $ARCHIVE" SHA256SUMS | sha256sum --check
gh attestation verify "$ARCHIVE" --repo ZelleoO/RouteWeaver
tar -xzf "$ARCHIVE"
sudo install -m 0755 "routeweaver-${VERSION}-linux-amd64/routeweaver" /usr/local/bin/routeweaver
routeweaver version
```

Если архив и файл `SHA256SUMS` загружены в разные каталоги, запускайте проверку из каталога, где находятся оба файла.

## Windows

1. Скачайте ZIP для `windows-amd64` или `windows-arm64` вместе с `SHA256SUMS`.
2. Проверьте SHA-256 архива и сравните его с соответствующей строкой в `SHA256SUMS`:

```powershell
Get-FileHash .\routeweaver-v1.0.0-windows-amd64.zip -Algorithm SHA256
```

3. Распакуйте **весь** каталог релиза, включая `routeweaver.exe` и `routeweaver-update-helper.exe`, в один каталог.
4. Запустите `routeweaver.exe version`.

Helper должен находиться рядом с CLI. Не удаляйте и не переименовывайте его: он выполняет замену после завершения основного процесса.

## macOS

Скачайте архив для Intel (`darwin-amd64`) или Apple Silicon (`darwin-arm64`), проверьте SHA-256, распакуйте и поместите бинарный файл в каталог из `PATH`. При первом запуске macOS может показать предупреждение Gatekeeper: проект не заявляет о наличии Apple code signing или notarization.

## Проверка новой версии CLI

Команда `update-check` проверяет последний стабильный GitHub Release, сравнивает SemVer с установленной версией и проверяет наличие архива для текущих `GOOS/GOARCH` и `SHA256SUMS`:

```bash
routeweaver update-check
# Для форка:
routeweaver update-check owner/repo
```

Команда только проверяет наличие обновления и выводит ссылки. Она не скачивает и не устанавливает файлы. Если релиз недоступен для текущей платформы или не содержит checksum manifest, команда завершится ошибкой.

## Автоматическое обновление CLI

На Linux, macOS и Windows установленную release-сборку можно обновить командой:

```bash
routeweaver self-update
# Для форка:
routeweaver self-update owner/repo
```

Команда загружает архив последнего стабильного релиза, проверяет размер по GitHub Release metadata, находит точную запись бинарного файла в `SHA256SUMS`, сверяет SHA-256 архива и извлекает только ожидаемый бинарный файл из tar.gz. Архив не распаковывается в файловую систему целиком. Перед атомарной заменой RouteWeaver сохраняет текущий бинарный файл рядом с ним как `routeweaver.previous` (точнее, `<путь-к-бинарному-файлу>.previous`). Если резервная копия уже существует, обновление останавливается и не перезаписывает её.

Откат:

```bash
routeweaver rollback-self-update
```

Откат восстанавливает предыдущий бинарный файл атомарной заменой и удаляет использованную резервную копию только после успешного восстановления.

**Ограничения:** Windows self-update использует отдельный `routeweaver-update-helper.exe`, который открывает handle родительского процесса, подтверждает готовность, дожидается его завершения и только затем заменяет бинарный файл. После обновления helper сохраняет предыдущую версию в `.previous`; rollback также выполняется через helper, а заменённая версия сохраняется в `.failed`. Результат операции записывается в `.update-result.json`. Если helper отсутствует (например, при обновлении старой установки, в которой его ещё не было), сначала вручную установите полный каталог из нового ZIP. Команды должны запускаться из установленной release-сборки, а не через `go run`. Для установки в защищённый каталог нужны соответствующие права. После обновления backup остаётся до отката; следующее обновление блокируется, пока предыдущая версия не восстановлена или backup не перемещён вручную.

**Модель доверия:** SHA256SUMS скачивается с того же GitHub Release, что и архив. Это обнаруживает повреждение/несовпадение содержимого, но не защищает от компрометации учётной записи или самого GitHub Release. Release workflow публикует GitHub build provenance attestation для каждого архива и SHA256SUMS. Перед ручным запуском проверь attestation командой ниже. Текущий автоматический self-updater проверяет SHA256SUMS, но пока не проверяет provenance attestation самостоятельно.

## Проверка происхождения сборки

Для проверки происхождения архива установи GitHub CLI и выполни:

```bash
gh attestation verify routeweaver-vX.Y.Z-linux-amd64.tar.gz --repo ZelleoO/RouteWeaver
```

Укажи точное имя скачанного ZIP/TAR.GZ для своей платформы. Команда проверяет GitHub build provenance attestation, привязанную к этому репозиторию и workflow. SHA256SUMS дополнительно проверяет целостность архива.

## Ручное обновление CLI

Скачайте архив новой версии, проверьте SHA-256 по `SHA256SUMS` и замените только бинарный файл. Не запускайте неподтверждённые архивы. SHA-256 из того же GitHub Release обнаруживает случайное повреждение, но не подтверждает подлинность издателя.

## Получение routing-data

После публикации первого routing-data Release скачайте и проверьте последний bundle:

```bash
routeweaver download-data ZelleoO/RouteWeaver .
routeweaver verify .
```

Команда выбирает последний опубликованный тег `routing-data-<run-id>-<attempt>` (старые `routing-data-N` тоже поддерживаются), а не последний Release вообще (поэтому публикация CLI `vX.Y.Z` не мешает обновлению данных). Она загружает обязательные файлы bundle и только те GeoData assets, которые объявлены в manifest. Domain-only и IP-only наборы поддерживаются без фиктивного второго файла. Команда проверяет URL, размеры, `SHA256SUMS`, manifest и content-addressed hash. Сначала все файлы попадают во временный staging; `build/latest.json` переключается атомарно только после успешной проверки. При ошибке предыдущая успешная сборка остаётся активной. По умолчанию используется репозиторий `ZelleoO/RouteWeaver`; для форка можно указать `owner/repo` и отдельный каталог данных:

```bash
routeweaver download-data owner/repo /var/lib/routeweaver
routeweaver verify /var/lib/routeweaver
```

Загрузка не применяет данные к live Xray и не перезапускает службы. После загрузки сначала проверьте bundle и подготовьте staging согласно руководству по безопасному развёртыванию. Пользовательские конфигурации, raw snapshots, state и артефакты данных храните отдельно от каталога установки программы. Не перезаписывайте ими файлы из нового архива.

## Проверка после установки

```bash
routeweaver version
routeweaver validate-config
routeweaver validate-sources
routeweaver validate-lists
```

Последние три команды проверяют конфигурации и списки из текущего рабочего каталога. Для собственных файлов передавайте пути явно там, где это поддерживается.

## Важные ограничения

- Автоматический self-update реализован для Linux/macOS и Windows через отдельный helper-процесс; для Windows требуется сохранить `routeweaver-update-helper.exe` рядом с CLI.
- Подпись исполняемых файлов и SBOM пока не публикуются; SHA-256 обнаруживает повреждение файла, но сам по себе не подтверждает происхождение релиза.
- GitHub Release workflow только собирает и публикует CLI. Он не загружает реальные источники маршрутизации и не изменяет конфигурацию Xray на серверах.
- `download-data` получает только уже опубликованные routing-data Releases. Самостоятельная загрузка внешних источников и сборка по-прежнему выполняются командой `update` с настроенным `config/sources.yaml`.
- В репозитории намеренно нет включённого `config/sources.yaml`: до проверки лицензий источников workflow обновления данных безопасно пропускает сборку. Для публикации routing-data releases администратор должен добавить рабочий реестр источников с подтверждённым правом распространения.
- Не запускайте `prepare-xray` на рабочей конфигурации без предварительной резервной копии и проверки staging согласно [руководству по безопасному развёртыванию](deployment-safety.md).
