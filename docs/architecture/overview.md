# Архитектура RouteWeaver

RouteWeaver — самостоятельный CLI/Builder для построения, проверки, обновления и безопасной подготовки политик маршрутизации Xray-core. Архитектура разделена на независимые этапы: получение данных, нормализация, применение политики, генерация артефактов, проверка и интеграция с целевой конфигурацией.

## Компоненты

1. **CLI (cmd/routeweaver)** — единая точка входа для проверки конфигураций и списков, загрузки и обновления источников, сборки и проверки routing-data, объяснения маршрута, подготовки Xray staging и работы с 3x-ui.
2. **Config (internal/config)** — строгая проверка YAML-политики и реестра источников, обязательных категорий, outbound tags, интервалов и лицензионных полей.
3. **Fetcher (internal/sources)** — ограниченная HTTPS-загрузка с проверкой TLS, защитой от SSRF, ограничением размера и времени, сохранением raw snapshots в локальном рабочем состоянии.
4. **Parser / Normalizer (internal/sources)** — разбор поддерживаемых форматов, нормализация доменов через IDNA, IPv4/IPv6 и CIDR, дедупликация и статистика отклонённых записей.
5. **Snapshot / State Manager (internal/sources)** — per-source state, интервалы обновления и last-known-good. Ошибка нового обновления не должна уничтожать последнее успешное состояние.
6. **Policy Engine (internal/routing)** — системные и пользовательские правила, локальные overrides, проверка приоритетов и объяснение решения.
7. **Conflict Detector / Aggregator (internal/aggregate)** — объединение внешних источников и ручных списков, обнаружение пересечений, разрешение конфликтов только по явной политике и блокировка публикации при неразрешённых внешних конфликтах.
8. **GeoData Builder (internal/geodata)** — генерация Xray-совместимых GeoSite/GeoIP protobuf assets.
9. **Xray Builder (internal/xray)** — генерация Xray routing JSON с реальными outbound tags из policy и без скрытого VPN → DIRECT fallback.
10. **Artifact / Release Verifier (internal/aggregate, internal/releasefeed)** — content-addressed bundles, manifest, SHA-256, независимая проверка состава и целостности, загрузка опубликованного routing-data Release и атомарное переключение локального указателя на последнюю успешную версию.
11. **Xray Staging (internal/deploy)** — безопасная подготовка отдельной staging-конфигурации из существующего Xray config и проверенного bundle; проверка тем же переданным Xray binary без изменения live-конфигурации.
12. **3x-ui Adapter (internal/threexui)** — HTTPS/Bearer API client, read-only inspection/diagnostics, локальный preview, offline validation и экспериментальный явный apply с backup, read-after-write, runtime-state check, route assertions и попыткой проверяемого rollback.
13. **Release Automation (.github/workflows)** — CI, тесты Xray/3x-ui, read-only аудит кандидатов источников, автоматизированное обновление данных при наличии допущенного registry, а также сборка и публикация CLI Releases по тегам.

## Граница ответственности

RouteWeaver управляет routing policy и жизненным циклом routing-data/configuration artifacts. Он:

- не реализует VPN-протоколы и не создаёт VPN-соединения;
- не привязан к конкретной географии, именам серверов или названиям outbound;
- не хранит VPN credentials, UUID или секреты подключений в policy/source registry;
- не должен самостоятельно придумывать или скачивать GeoIP/GeoSite из неизвестных источников;
- не является DNS-сервером и не перехватывает автоматически DNS-запросы приложений; optional Xray DNS policy/config generation поддерживает UDP/TCP/DoH для встроенного resolver с явным outbound routing и fail-closed fallback; DoT и routed DoQ не входят в v1, а 3x-ui отклоняет DNS-enabled fragments до реализации безопасного сохранения panel DNS state;
- не считает доступность JSON feed доказательством права на публичную перепубликацию данных.

Администратор задаёт реальные outbound tags в policy и существующей Xray-конфигурации. В v1 поддерживается один DIRECT и один VPN outbound; мульти-VPN остаётся будущим расширением.

## Политика маршрутизации v1

Порядок принятия решения является контрактом для Policy Engine, Xray Builder и интеграционных тестов:

1. Системные и защитные правила.
2. blocked → BLOCK.
3. private → DIRECT.
4. force-vpn → настроенный VPN outbound.
5. force-direct → DIRECT.
6. blocked-domains, blocked-ipv4, blocked-ipv6 → VPN outbound.
7. Неизвестные назначения → DIRECT.

- blocked — явный пользовательский запрет соединения, выше Force-правил.
- private — локальные, частные и специальные назначения, которые не должны случайно уходить в VPN.
- Географические blocked-списки означают необходимость использовать VPN, а не BLOCK.
- force-vpn выше force-direct.
- Доменные правила совпадают с точным доменом и его поддоменами, но не с посторонними похожими именами.
- Поддерживаются IPv4, IPv6, TCP и UDP, включая QUIC.
- При отказе VPN выбранное VPN-направление не должно незаметно переключаться на DIRECT.

## Поток обновления данных

1. CLI читает проверенный source registry и routing policy.
2. Для каждого включённого источника проверяется интервал обновления.
3. Fetcher загружает данные с ограничениями безопасности; raw snapshot остаётся локальным и не публикуется в Release.
4. Parser нормализует записи и применяет source quality gates.
5. State Manager обновляет last-known-good только после успешной проверки.
6. Aggregator объединяет внешние данные и ручные overrides, формирует отчёт конфликтов.
7. Builder создаёт routing JSON, GeoSite/GeoIP, manifest и checksums.
8. Verifier независимо проверяет bundle; публикация возможна только после успешных проверок.
9. Клиент загружает опубликованный bundle через download-data, проверяет URL, размеры, checksum и manifest, а затем атомарно переключает локальный build/latest.json.

Если источник не прошёл проверку или возник неразрешённый конфликт, новая версия не должна заменять последнюю успешную сборку. Неоднозначные права на данные — основание оставить источник выключенным, а не обходить проверку.

## Интеграция с Xray и 3x-ui

### Обычный Xray

`prepare-xray` проверяет существующие outbound tags, формирует отдельный staging-комплект и валидирует его переданным Xray binary; сама команда не меняет live-конфигурацию. Для Linux с systemd дополнительно реализован отдельный guarded activation через `activate-xray`: preflight проверяет systemd unit и staging тем же Xray binary, затем транзакция с journal останавливает службу, сохраняет предыдущий каталог config+GeoData, переключает staging в active path, запускает службу и проверяет её состояние. При ошибке активация выполняет rollback; `recover-xray` обрабатывает незавершённую транзакцию, а `rollback-xray` позволяет явно вернуть backup. Опциональный `traffic-checks.json` добавляет HTTPS/TCP probes через loopback SOCKS5 с проверкой TLS, HTTP status и ожидаемого body marker до фиксации транзакции.

Это ограниченный guarded deployment, а не полная production matrix: поддерживается только Linux/systemd; остаются открытыми Windows и другие init systems, отдельный service user/group, backup Xray binary и systemd unit, DNS/DoQ, QUIC и полноценные egress checks.

### 3x-ui

Адаптер поддерживает read-only inspection/diagnostics, локальный preview, offline validation и экспериментальный apply-3xui --confirm. Guarded apply ограничивает изменяемые поля, создаёт backup, повторно проверяет template, выполняет read-after-write, проверяет runtime state и при наличии route-checks.json проверяет ожидаемые решения активного Xray router с попыткой rollback при несовпадении.

Проверенный E2E закреплён на 3x-ui 3.12.0 и Xray-core 26.11.9. Это не является матрицей совместимости и не делает адаптер production-ready: API не предоставляет compare-and-swap, проверка routeTest подтверждает выбор outbound, но не фактическую доставку трафика, внешний IP, DNS, DNS leaks или полноценный QUIC handshake. Стандартные и неизвестные правила панели нельзя автоматически удалять или переписывать; несовместимые template должны приводить к безопасному отказу.

## Проверки и подтверждённые границы

CI включает Go tests/build/vet, проверки workflow, проверки сгенерированного routing JSON закреплённым Xray-core, тесты staging, live routing harness через SOCKS5 и контролируемые локальные DNS upstream, а также изолированный real-panel E2E для закреплённой версии 3x-ui.

Уже проверенные сценарии включают BLOCK/PRIVATE/Force/географические правила, домены и IP, IPv4/IPv6, TCP и UDP/443, DNS UDP/TCP/DoH/DoT через локальные upstream, TLS SNI/HTTP Host sniffing, отсутствие DIRECT fallback при недоступном VPN SOCKS endpoint и route assertions/rollback на изолированной панели.

Эти проверки не заменяют ещё необходимые испытания с публичными DNS upstream, DoQ, реальным QUIC handshake, DNS leak scenarios, несколькими версиями 3x-ui/Xray и целевыми production ОС. Успешный CI подтверждает конкретные тесты, но не наличие лицензированных production feeds, настоящего routing-data Release или полной production-интеграции.

## Текущие ограничения продукта

- В репозитории нет допущенного рабочего config/sources.yaml; ежедневное обновление данных намеренно пропускает сборку без него.
- CLI self-update реализован для Linux/macOS и Windows через paired CLI/Helper updater v2; обязательная проверка GitHub provenance и SHA-256, парный rollback и crash recovery покрыты CI. Опубликованный Windows amd64 цикл RC.2 → RC.4 прошёл на чистом GitHub-hosted runner; независимый review, пользовательское Windows-железо и остальные OS/architectures остаются открытыми.
- Реальный routing-data Release ещё не опубликован; downloader проверен на синтетических bundles.
- Генерируется базовый optional Xray DNS block для UDP/TCP/DoH; системный DNS interception, DoT и routed DoQ не заявляются.
- Для обычного Xray реализован ограниченный guarded activation на Linux/systemd; полная production deployment matrix и проверки на других ОС/init systems не завершены.
- 3x-ui apply остаётся экспериментальным и проверен на одной закреплённой версии.
- Стабильный v1.0.0 нельзя выпускать до выполнения обязательных критериев docs/release-readiness.md.

## Принцип развития

Продолжать с текущей архитектуры и рабочей ветки, закрывая блокеры конечного продукта по одному. Не начинать проект заново, не менять согласованную политику без решения владельца, не активировать источники с неподтверждёнными правами, не считать тестовые fixtures production data и не объявлять экспериментальные операции production-ready.


## CLI self-update

Модуль `internal/updater` реализует self-update для Linux/macOS и Windows. Updater проверяет размер и SHA-256 архива, затем обязательную GitHub build provenance attestation для точного release asset; verifier связывает digest, repository, tag/ref, source commit, release workflow, certificate identity и SLSA claims. При отсутствии или несовпадении provenance установка завершается fail-closed до изменения установленного бинарного файла или backup; checksum-only fallback отсутствует. На Windows CLI извлекает CLI и Helper из одного проверенного архива и запускает staged Helper как отдельный worker. Protocol-v2 journal, paired backups, durable rollback manifest, recovery и `rollback-self-update` обеспечивают согласованное обновление/восстановление пары. Manifest фиксирует SHA-256 предыдущего и установленного CLI/Helper; missing, corrupted or mismatched backup fails closed. Для старого protocol-v2 CLI staged v2 helper создаёт manifest только из валидированного `prepared` journal. Опубликованный Windows amd64 цикл RC.2 → RC.4 прошёл на чистом GitHub-hosted runner; Linux/macOS lifecycle CI не заменяет отдельную published-archive acceptance на этих платформах. Обычный self-update выбирает последний стабильный Release; prerelease используется только в acceptance harness.
