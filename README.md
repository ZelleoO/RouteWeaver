# RouteWeaver

**Инструмент для сбора, нормализации, проверки и подготовки политик маршрутизации Xray-core.**

RouteWeaver объединяет данные из нескольких источников, применяет прозрачные правила маршрутизации и готовит проверяемые артефакты для Xray-core. Проект развивается как независимый Open Source-инструмент для системных администраторов.

> **Статус:** опубликован prerelease `v1.0.0-rc.4`; стабильный `v1.0.0` ещё не готов. CLI/Builder, routing-data pipeline, базовая DNS policy, Xray staging и paired Windows updater реализованы и проверяются CI. Production feeds, реальный routing-data Release, внешняя network acceptance, production Xray/3x-ui и независимый review остаются открытыми. Не используйте проект для автоматической перезаписи production-конфигурации без отдельной проверки и подтверждения.

## Возможности текущей версии

- строгая проверка YAML-политики и реестра источников;
- нормализация доменов (включая IDN → punycode), IPv4/IPv6 и CIDR;
- проверка источников на разрешение публичного распространения;
- ограниченная HTTPS-загрузка с защитой от SSRF;
- сохранение исходных снимков и SHA-256 metadata;
- дедупликация и проверка содержимого по техническим категориям;
- per-source quality gates: минимальный объём списка, порог резкого изменения и опциональные строгие лимиты на пропуск malformed domain records;
- агрегация источников и локальных ручных списков, обнаружение пересекающихся доменных/IP-правил;
- отчёт о конфликтах: локальные ручные исключения разрешаются по policy precedence, конфликты внешних источников блокируют публикацию;
- версионированное сохранение агрегатов с атомарным указателем на последнюю успешную сборку;
- генерация Xray routing JSON с пользовательскими outbound tags и явным DIRECT fallback;
- генерация Xray-совместимых GeoSite/GeoIP protobuf assets с контрольными суммами;
- CLI для проверки конфигураций, списков, объяснения маршрута, целостности release, безопасной подготовки Xray config в staging, self-update и rollback с обязательной проверкой GitHub build provenance (Windows — парное обновление CLI/Helper v2 с durable rollback manifest);
- интеграция с 3x-ui: read-only inspection, локальный preview, offline-валидация, экспериментальный явный apply с backup/read-after-write/rollback и автоматической проверкой route baseline после восстановления, опциональными `route-checks.json` внутри транзакции и `route-test-3xui` для проверки решения активного Xray router через routeTest API (без отправки реального трафика); отдельный E2E workflow собирает закреплённую 3x-ui 3.12.0 и проверяет live routing на изолированной панели.

Гибридный workflow ежедневного обновления и публикации наборов данных уже реализован, но намеренно не запускает сборку без `config/sources.yaml` с проверенными источниками и лицензиями. CLI умеет скачивать последний опубликованный `routing-data-<run-id>-<attempt>` Release (старые `routing-data-N` также поддерживаются) командой `download-data`, проверять SHA256SUMS, manifest и content-addressed bundle и атомарно обновлять локальный `build/latest.json`. Данные также можно собирать из настроенных источников командой `update`. Production routing rules уже используют GeoSite/GeoIP selectors; CI проверяет их загрузку в Xray-core 26.11.9. CLI-команда `verify` проверяет SHA256SUMS, manifest и целостность bundle. Базовая optional DNS-конфигурация Xray поддерживает UDP/TCP/DoH для встроенного resolver и явную маршрутизацию DNS через выбранный outbound. Это не DNS-сервер и не автоматический перехват DNS всего трафика; DoT и routed DoQ не входят в v1, а 3x-ui fail-closed отклоняет DNS-enabled fragments. Workflow публикации CLI готов: при создании тега `vX.Y.Z` GitHub Actions собирает архивы для Linux, Windows и macOS (amd64/arm64), формирует SHA256SUMS и публикует GitHub Release. Команда `update-check` проверяет последний стабильный CLI Release, сравнивает SemVer и наличие platform archive + `SHA256SUMS`. `self-update` выполняет безопасное обновление с проверкой SHA-256 и обязательной GitHub build provenance; `rollback-self-update` восстанавливает предыдущую версию. На Windows CLI и Helper обновляются как единая транзакционная пара. Опубликован prerelease `v1.0.0-rc.4`; стабильный `v1.0.0` ещё не выпущен. Команда `prepare-xray` уже умеет проверять outbound tags, создавать отдельный staging config с GeoData и валидировать его через указанный Xray binary; live config не меняется. Для обычной установки Xray добавлен guarded deployment на Linux/systemd: `activate-xray` сверяет systemd unit с проверяемым Xray binary и управляемыми config/assets paths; проверяет владельца и group/world write permissions; повторно валидирует staging; затем сохраняет предыдущий полный каталог config+GeoData, переключает active directory, запускает службу и проверяет её systemd active state; `rollback-xray` возвращает сохранённый каталог, а `recover-xray` обрабатывает незавершённую транзакцию по журналу. Для обычного Xray `activate-xray` теперь дополнительно принимает необязательный `traffic-checks.json`: после запуска службы RouteWeaver выполняет реальные HTTPS GET через локальный loopback SOCKS5 inbound, проверяет TLS-сертификат, HTTP status и ожидаемый маркер ответа; при любой ошибке до фиксации транзакции автоматически возвращает предыдущий каталог. Отдельная команда `probe-xray` позволяет повторить такую проверку вручную. Проверки ограничены HTTPS/TCP и не доказывают сами по себе ожидаемый внешний IP, DNS leak или QUIC; для подтверждения egress endpoint должен возвращать проверяемый оператором маркер (например, ожидаемый публичный IP). Это ещё не полный production deployment: пока поддерживается только Linux/systemd, service должен иметь доступ к закрытому staging (текущая схема рассчитана на root), а бинарный файл Xray и systemd unit не входят в backup. Для 3x-ui добавлен экспериментальный `apply-3xui --confirm`: он создаёт новый backup полного template, проверяет актуальность preview, выполняет read-after-write и проверку состояния Xray, а при неопределённом результате пытается восстановить исходный template. Это ещё не production-ready deployment: API панели не поддерживает compare-and-swap, health check не проверяет реальный трафик/DNS/VPN, а изолированный E2E подтвердил успешный apply и активный route selection на закреплённых 3x-ui 3.12.0/Xray-core 26.11.9; реальный traffic/DNS/QUIC и матрица версий ещё не проверены; rollback после намеренного route assertion mismatch проверен на изолированной панели 3.12.0 с восстановлением template, состояния Xray и routeTest baseline. Стандартный шаблон 3x-ui с `geoip:private` block и `direct.finalRules` конфликтует с политикой `private → DIRECT`, поэтому адаптер намеренно откажется от него, пока администратор отдельно не согласует защитные правила; RouteWeaver не удаляет их автоматически. Для обратимого apply также требуется, чтобы в текущем template уже было ровно одно внутреннее API-rule на первой позиции; отсутствие API-rule или любые дополнительные routing rules приводят к отказу. Xray routing JSON проверяется отдельным smoke test через закреплённый Xray-core v26.11.9.

## Политика маршрутизации v1

Порядок принятия решения:

1. Системные и защитные правила.
2. `blocked` → `BLOCK` — пользовательский запрет соединения.
3. `private` → `DIRECT` — локальные, частные и специальные адресные диапазоны, включая multicast и unspecified.
4. `force-vpn` → настроенный VPN outbound.
5. `force-direct` → `DIRECT`.
6. Географические списки `blocked-domains`, `blocked-ipv4`, `blocked-ipv6` → VPN outbound.
7. Неизвестное назначение → `DIRECT`.

Администратор задаёт реальные outbound tags. RouteWeaver не предполагает, что VPN outbound обязательно называется `proxy`, `vpn` или `fi-exit`.

## Поддерживаемые технические категории

- `blocked-domains`
- `blocked-ipv4`
- `blocked-ipv6`
- `force-vpn`
- `force-direct`
- `blocked`
- `private` — системные локальные и частные сети

Тематические категории (AI, социальные сети, видео и т. п.) не входят в обязательную схему v1.

## Быстрый старт для разработчика

Для сборки из исходников требуется Go 1.27 или новее.

Репозиторий использует SHA-256 Git object format. Для локального клонирования нужен современный Git с поддержкой SHA-256:

```bash
git clone --object-format=sha256 https://github.com/ZelleoO/RouteWeaver.git
cd RouteWeaver
go test ./...
go run ./cmd/routeweaver version
```

Обычный SHA-1-клиент Git может завершиться ошибкой `mismatched algorithms: client sha1; server sha256`. CI скачивает исходный архив через GitHub REST API.

## Команды CLI

Проверка примеров конфигурации и локальных списков:

```bash
go run ./cmd/routeweaver validate-config
go run ./cmd/routeweaver validate-sources
go run ./cmd/routeweaver validate-lists
# Проверка и объяснение маршрута по собственной policy.yaml
go run ./cmd/routeweaver validate-lists config/policy.yaml
go run ./cmd/routeweaver explain domain example.com config/policy.yaml
go run ./cmd/routeweaver explain ip 1.1.1.1 config/policy.yaml

# Read-only inspection of an existing 3x-ui Xray template (HTTPS + Bearer token)
# ROUTEWEAVER_3XUI_TOKEN must be set in the environment
go run ./cmd/routeweaver inspect-3xui https://panel.example.com/<panel-path>

# Build a local 3x-ui preview (no panel write; output contains sensitive Xray config)
go run ./cmd/routeweaver plan-3xui https://panel.example.com/<panel-path> /var/lib/routeweaver ./protected/routeweaver-preview.json
# Проверка полного preview тем же Xray binary, что установлен в целевой панели
# stdout/stderr Xray скрываются, чтобы не раскрыть секреты из конфига
go run ./cmd/routeweaver validate-3xui-preview /var/lib/routeweaver ./protected/routeweaver-preview.json /usr/local/bin/xray
# Явное применение с новым backup-файлом; команда требует --confirm
# Backup содержит полный Xray config и секреты — храните его в защищённом каталоге
go run ./cmd/routeweaver apply-3xui --confirm https://panel.example.com/<panel-path> /var/lib/routeweaver ./protected/routeweaver-preview.json /usr/local/bin/xray ./protected/backup-before-routeweaver.json
go run ./cmd/routeweaver explain domain example.com
go run ./cmd/routeweaver explain ip 1.1.1.1

# Скачать последний опубликованный routing-data bundle и проверить его
go run ./cmd/routeweaver download-data ZelleoO/RouteWeaver .

# Проверить наличие новой стабильной версии RouteWeaver
go run ./cmd/routeweaver update-check

# Обновить установленную release-сборку (Linux/macOS; не через go run)
routeweaver self-update

# Откатить последнюю замену бинарного файла
routeweaver rollback-self-update

# Проверка локальной сборки
go run ./cmd/routeweaver verify .

# Подготовка отдельной staging-конфигурации (исходный config не изменяется)
go run ./cmd/routeweaver prepare-xray . /etc/xray/config.json /usr/local/bin/xray ./xray-staging

# Guarded activation for a systemd-managed Xray instance (Linux only)
# The systemd unit must use current/config.json and current/assets.
sudo routeweaver activate-xray --confirm /var/lib/routeweaver-xray/current \
  /var/lib/routeweaver-xray/stage /var/lib/routeweaver-xray/backup-previous \
  /usr/local/bin/xray xray.service

# Explicit rollback after operator traffic checks
sudo routeweaver rollback-xray --confirm /var/lib/routeweaver-xray/current \
  /var/lib/routeweaver-xray/backup-previous /var/lib/routeweaver-xray/failed-new \
  /usr/local/bin/xray xray.service
```

Загрузка одного включённого источника после проверки его лицензии:

```bash
go run ./cmd/routeweaver fetch-source <source-id> config/sources.yaml .
go run ./cmd/routeweaver build config/sources.yaml . config/policy.yaml
go run ./cmd/routeweaver update config/sources.yaml . config/policy.yaml
```

`fetch-source` сохраняет исходный ответ и метаданные в `snapshots/raw/`, проверяет и нормализует содержимое, применяет `min_entries` и `max_change_percent`, затем обновляет last-known-good состояние источника только после прохождения всех проверок. Порог изменения сравнивает количество уникальных записей с предыдущим успешным состоянием; превышение считается ошибкой источника и обрабатывается через `on_error`. Повторите для каждого включённого источника. `build` объединяет сохранённые успешные состояния, генерирует Xray routing JSON, записывает отчёт конфликтов и публикует версионированный агрегат только при отсутствии конфликтов. Примерный источник в репозитории намеренно выключен.

## Структура

- `cmd/routeweaver` — CLI.
- `internal/config` — YAML-схемы и валидация.
- `internal/routing` — нормализация и Policy Engine.
- `internal/sources` — Fetcher, парсеры, ingestion и raw snapshots.
- `internal/aggregate` — объединение данных, конфликты и версионированные агрегаты.
- `internal/deploy` — подготовка Xray staging, потоковая проверка GeoData, транзакционная активация/rollback/recovery и Linux systemd adapter.
- `internal/threexui` — 3x-ui API, preview и guarded deployment.
- `config/` — примеры конфигурации и ручных списков.
- `docs/` — документация и архитектурные решения.

## Документация

- [Архитектура RouteWeaver](docs/architecture/overview.md)
- [Цель конечного продукта и критерии завершения](docs/product-goal-and-acceptance.md)
- [Реестр источников и лицензии](docs/sources.md)
- [Аудит происхождения и прав на распространение данных](docs/source-audit.md)
- [Загрузка источников и исходные снимки](docs/fetcher-and-snapshots.md)
- [Конфликты и гибридная публикация](docs/conflicts-and-publication.md)
- [Формат агрегированных артефактов](docs/build-artifacts.md)
- [Генерация правил Xray-core](docs/xray-routing.md)
- [Безопасное развёртывание Xray, резервное копирование и откат](docs/deployment-safety.md)
- [Установка и обновление CLI](docs/release-install.md)
- [Контрольный список первого стабильного релиза](docs/release-readiness.md)
- [Формат GeoSite/GeoIP](docs/geodata.md)
- [Автоматическое обновление и гибридная публикация](docs/update-process.md)
- [Политика](config/policy.example.yaml)
- [Источники](config/sources.example.yaml)
- [Ручные правила](config/overrides/README.md)

## Безопасность

Не добавляйте в репозиторий UUID, приватные ключи, пароли, API-токены, секреты панелей или реальные приватные конфигурации серверов.

RouteWeaver не реализует VPN-протоколы и не создаёт VPN-учётные данные. `apply-3xui` — экспериментальная команда, а не production-гарантия: она требует явного `--confirm`, сохраняет полный Xray template в новый файл (содержащий секреты), перепроверяет исходную конфигурацию, проверяет read-after-write и состояние процесса Xray, а при ошибке пытается восстановить backup. API 3x-ui не предоставляет compare-and-swap и транзакционного rollback; одновременное ручное изменение панели может создать гонку. Если автоматический откат не подтверждён, backup нужно сохранить и восстановить вручную через панель. Перед использованием проверьте процедуру на изолированной тестовой 3x-ui.

## Лицензия

Собственный код проекта распространяется по Apache License 2.0. Сторонние наборы данных сохраняют собственные лицензии и условия распространения. Перед включением источника в публичные артефакты необходимо проверить разрешение на распространение.
