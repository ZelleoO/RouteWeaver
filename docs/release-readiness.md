# Контрольный список первого стабильного релиза

Этот документ отделяет готовность исходного кода от готовности публичного продукта и данных маршрутизации. Наличие успешного CI само по себе не означает, что RouteWeaver готов автоматически управлять production Xray.

## Уже подтверждено

- [x] Публичный репозиторий и лицензия Apache-2.0.
- [x] Go unit tests, vet и build в GitHub Actions.
- [x] Проверка workflow-файлов через actionlint.
- [x] Проверка сгенерированного routing JSON реальным Xray-core v26.11.9.
- [x] End-to-end проверка `prepare-xray` на тестовой конфигурации и GeoData.
- [x] Реальная проверка через закреплённый Xray-core для bundle с обоими GeoData-файлами, IP-only и domain-only; staging копирует только присутствующие файлы.
- [x] Live routing integration через SOCKS5 на Xray-core v26.11.9: фактический выбор outbound для BLOCK, PRIVATE, Force VPN, Force Direct/domain-vs-IP, blocked domains, IPv4 и IPv6.
- [x] TCP и UDP/443 routing assertions; недоступный VPN SOCKS endpoint не должен приводить к DIRECT fallback.
- [x] DNS UDP, DNS TCP, DNS-over-HTTPS и DNS-over-TLS через локальные контролируемые upstream: Xray IPOnDemand получает A-запись из blocked-ipv4 и выбирает VPN outbound.
- [x] TLS SNI и HTTP Host sniffing: ClientHello/HTTP-запрос с Force VPN доменом при исходном IP-назначении выбирает VPN outbound.
- [x] Сборка CLI для Windows amd64 в CI.
- [x] Проверки качества источников: минимальный размер, резкое изменение, некорректные записи и last-known-good.
- [x] Manifest сохраняет по каждому внешнему источнику доказательство прав, атрибуцию, право коммерческого повторного использования и ShareAlike-условия.
- [x] Staging не изменяет live-конфигурацию Xray.
- [x] Добавлен 3x-ui API client: HTTPS/Bearer auth, запрет redirects, response-size limit, чтение реального controller wire format и проверка Xray template/outbound tags.
- [x] Добавлены read-only inspect/diagnose/plan команды; диагностика собирает все известные блокеры, preview сохраняет неизвестные поля и отказывается перезаписывать unmanaged rules.
- [x] Добавлен экспериментальный guarded apply-3xui: backup, повторная проверка текущего template, offline Xray validation, read-after-write, runtime state check и попытка rollback.
- [x] Изолированный real-panel E2E на 3x-ui 3.12.0 + Xray-core 26.11.9: реальный API write/read-back и 13 live route assertions на доменах, IPv4/IPv6, UDP/443 и пересечениях приоритетов.
- [x] Опциональный route-checks.json встроен в Apply transaction: preflight проверяет destinations/outbound tags и снимает активный route baseline до backup/write; после write/read-back проверяются ожидаемые outbounds, mismatch вызывает rollback, а после rollback template/runtime/route baseline проверяются повторно. Mock tests и negative real-panel E2E подтверждают восстановление (Run #52); Run #54 дополнительно подтвердил автоматическую baseline capture/verification внутри Apply.
- [x] Raw upstream snapshots не попадают в публичные workflow artifacts или Release; workflow сохраняет их только в локальном состоянии runner для обработки.
- [x] Команда `update` соблюдает per-source `update_interval`; unit tests проверяют новый, просроченный, актуальный и повреждённый source state.
- [x] CI cross-build для шести целей и smoke-проверка структуры архивов/NOTICE.
- [x] Windows CI запускает собранный CLI-бинарный файл и проверяет его версию и основные команды.
- [x] Реализована команда `download-data`: выбор последнего `routing-data-N` (не CLI Release), allowlist GitHub asset URLs, лимиты размеров, проверка SHA256SUMS/manifest/content hash и атомарное обновление локального latest pointer.
- [x] Unit tests для скачивания bundle, повреждённых checksum, неподтверждённого URL, повторного bundle и сохранения last-known-good.
- [x] Проведён первичный аудит происхождения и лицензий источников; неподтверждённые feeds оставлены выключенными (см. `source-audit.md`).

## Обязательные условия до объявления v1.0.0

- [x] Зафиксировать границы текущего v1: самостоятельный CLI/Builder, автоматизация обновления routing-data через GitHub Actions, генерация Xray routing JSON и GeoSite/GeoIP, проверка bundle, безопасная подготовка Xray staging, ограниченный guarded activation обычного Xray на Linux/systemd и экспериментальный guarded apply через 3x-ui API. Полная production deployment matrix обычного Xray и production-ready 3x-ui adapter остаются вне подтверждённой готовности.
- [ ] Проверить и включить публичные источники для реально используемых внешних категорий `blocked-domains`, `blocked-ipv4` и `blocked-ipv6` (если для категории выбран внешний feed). `blocked`, `private`, `force-vpn` и `force-direct` остаются системными/локальными правилами и не требуют внешних feed. Для каждого включаемого источника подтвердить лицензию, право публичного распространения, коммерческое повторное использование, отсутствие ShareAlike-ограничений и атрибуцию. Непроверенные списки не включать.
- [ ] Провести полный end-to-end прогон обновления routing data с рабочим `config/sources.yaml`: успешная сборка, manifest, GeoSite/GeoIP, checksums и публикация data Release.
- [ ] Проверить негативные сценарии обновления: недоступный источник, пустой/повреждённый список, превышение порога изменений, внешний конфликт и сохранение последнего успешного bundle.
- [ ] Выпустить тестовый prerelease через tag-triggered Release workflow, скачать реальные архивы, проверить опубликованный `SHA256SUMS` и запустить готовые бинарные файлы на целевых ОС.
- [x] Сверить README, документацию установки, ограничения DNS, источники данных и deployment safety с фактическим поведением CLI.
- [ ] Закрыть production-интеграцию Xray/3x-ui: нужны матрица версий, проверка реального трафика/DNS/QUIC и расширение уже существующего Linux/systemd live deployment path обычного Xray на поддерживаемые способы установки и целевые ОС.
- [x] Реализован CLI-путь получения последнего опубликованного routing-data Release через `download-data` с повторной локальной проверкой через `verify`.
- [ ] Проверить загрузку на реальном опубликованном routing-data Release после включения лицензированных источников.
- [ ] Проверить публичные/боевые DNS upstream, DoQ, QUIC sniffing, DNS leaks и реальное поведение IPOnDemand с внешним DNS. Уже проверены DNS UDP/TCP через локальные upstream, TCP/UDP outbound selection, IPv4/IPv6, UDP/443 и отсутствие DIRECT fallback при недоступном VPN на локальном Xray harness; полноценный QUIC handshake и реальные DNS-сценарии остаются открытыми.
- [ ] Убедиться, что в Release нет секретов, непроверенных сторонних данных или файлов рабочего состояния.
- [ ] Только после прохождения проверок создать стабильный тег `v1.0.0`.

## Известные ограничения текущей реализации

- В репозитории нет рабочего `config/sources.yaml`; ежедневное обновление данных намеренно завершается безопасным пропуском.
- `config/sources.example.yaml` содержит только выключенный демонстрационный источник.
- CLI не выполняет self-update.
- `download-data` реализован и проверен на синтетических bundle в unit tests, но пока не прошёл проверку против реального опубликованного data Release: такого Release ещё нет, поскольку источники не активированы.
- DNS-политика документирована, но RouteWeaver не генерирует полный DNS-блок Xray и не заменяет DNS-сервер.
- `prepare-xray` для обычного Xray создаёт и проверяет staging, но сам не меняет live-конфигурацию. Отдельный `activate-xray` реализует guarded activation только для Linux/systemd: transaction journal, backup config+GeoData, переключение каталога, service health check, rollback/recovery и опциональные HTTPS/TCP probes через loopback SOCKS5. Полная production matrix не закрыта: Windows/другие init systems, отдельный service user/group, backup systemd unit/Xray binary, DNS/DoQ, QUIC и полноценные egress checks остаются открытыми. 3x-ui apply prototype ограничен совместимыми template и не считается production-ready.
- 3x-ui stock template с дополнительными routing rules или private finalRules намеренно отклоняется; ручная миграция и согласование защиты обязательны. API не предоставляет compare-and-swap; rollback после route assertion failure проверен mock API и negative E2E на закреплённой 3x-ui 3.12.0; сама транзакция теперь сравнивает route baseline после rollback. Проверка нескольких версий остаётся открытой. routeTest проверяет выбор outbound, но не внешний трафик/IP/DNS/QUIC.
- SHA256SUMS защищает от незаметного повреждения, но не заменяет подпись релиза и provenance/SBOM.

## Решение о выпуске

Не создавать тег `v1.0.0`, пока обязательные условия выше не выполнены или пока владелец проекта явно не сузит публичное обещание релиза до уже реализованного набора возможностей. Нельзя описывать ручные операции как автоматические.
