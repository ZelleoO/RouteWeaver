# Установка и обновление RouteWeaver CLI

## Готовые сборки

Каждый тег вида `vX.Y.Z` запускает GitHub Actions workflow, который собирает CLI для:

| ОС | Архитектура | Архив |
|---|---|---|
| Linux | amd64 | `.tar.gz` |
| Linux | arm64 | `.tar.gz` |
| Windows | amd64 | `.zip` |
| Windows | arm64 | `.zip` |
| macOS | amd64 (Intel) | `.tar.gz` |
| macOS | arm64 (Apple Silicon) | `.tar.gz` |

Каждый архив содержит бинарный файл RouteWeaver, README, Apache License 2.0, NOTICE, документацию и примеры конфигураций. Релиз также содержит `SHA256SUMS`. CI проверяет сборку для всех шести целевых платформ, структуру архивов и наличие обязательных лицензионных файлов.

Сборки создаются с `CGO_ENABLED=0`, без сторонних runtime-зависимостей. Для генерации и проверки Xray staging дополнительно нужен отдельный бинарный файл Xray-core подходящей версии.

## Linux

1. Откройте [страницу Releases](https://github.com/ZelleoO/RouteWeaver/releases).
2. Скачайте архив для своей архитектуры.
3. Проверьте контрольную сумму по опубликованному `SHA256SUMS`.
4. Распакуйте архив и установите бинарный файл в каталог из `PATH`.

Пример для Linux amd64 (замените версию на нужную):

```bash
VERSION=v1.0.0
ARCHIVE="routeweaver-${VERSION}-linux-amd64.tar.gz"
grep -F "  $ARCHIVE" SHA256SUMS | sha256sum --check
tar -xzf "$ARCHIVE"
sudo install -m 0755 "routeweaver-${VERSION}-linux-amd64/routeweaver" /usr/local/bin/routeweaver
routeweaver version
```

Если архив и файл `SHA256SUMS` загружены в разные каталоги, запускайте проверку из каталога, где находятся оба файла. Перед установкой убедитесь, что в проверяемом списке присутствует именно скачанный архив.

## Windows

1. Скачайте ZIP для `windows-amd64` или `windows-arm64`.
2. Скачайте `SHA256SUMS` и проверьте хеш архива средствами PowerShell:

```powershell
Get-FileHash .\routeweaver-v1.0.0-windows-amd64.zip -Algorithm SHA256
```

3. Сравните значение SHA256 с соответствующей строкой в `SHA256SUMS`.
4. Распакуйте архив и запустите `routeweaver.exe version`.

## macOS

Скачайте архив для Intel (`darwin-amd64`) или Apple Silicon (`darwin-arm64`), проверьте SHA-256, распакуйте и поместите бинарный файл в каталог из `PATH`. При первом запуске macOS может показать предупреждение Gatekeeper: проект не заявляет о наличии Apple code signing или notarization.

## Обновление CLI

Скачайте архив новой версии, проверьте SHA-256 и замените только бинарный файл.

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

- Автоматический self-update в CLI не реализован: обновление выполняется скачиванием нового архива.
- Подпись исполняемых файлов и SBOM пока не публикуются; SHA-256 обнаруживает повреждение файла, но сам по себе не подтверждает происхождение релиза.
- GitHub Release workflow только собирает и публикует CLI. Он не загружает реальные источники маршрутизации и не изменяет конфигурацию Xray на серверах.
- `download-data` получает только уже опубликованные routing-data Releases. Самостоятельная загрузка внешних источников и сборка по-прежнему выполняются командой `update` с настроенным `config/sources.yaml`.
- В репозитории намеренно нет включённого `config/sources.yaml`: до проверки лицензий источников workflow обновления данных безопасно пропускает сборку. Для публикации routing-data releases администратор должен добавить рабочий реестр источников с подтверждённым правом распространения.
- Не запускайте `prepare-xray` на рабочей конфигурации без предварительной резервной копии и проверки staging согласно [руководству по безопасному развёртыванию](deployment-safety.md).
