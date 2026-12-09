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
- [x] Добавлен read-only 3x-ui API client: HTTPS/Bearer auth, запрет redirects, response-size limit, проверка Xray template и outbound tags; write endpoints не вызываются.
- [x] Добавлен локальный 3x-ui routing preview: сохраняет неизвестные поля, проверяет outbound tags, отказывается перезаписывать существующие пользовательские rules и создаёт preview только новым защищённым файлом; live API write не выполняется.
- [x] Raw upstream snapshots не попадают в публичные workflow artifacts или Release; workflow сохраняет их только в локальном состоянии runner для обработки.
- [x] Команда `update` соблюдает per-source `update_interval`; unit tests проверяют новый, просроченный, актуальный и повреждённый source state.
- [x] CI cross-build для шести целей и smoke-проверка структуры архивов/NOTICE.
- [x] Windows CI запускает собранный CLI-бинарный файл и проверяет его версию и основные команды.
- [x] Реализована команда `download-data`: выбор последнего `routing-data-N` (не CLI Release), allowlist GitHub asset URLs, лимиты размеров, проверка SHA256SUMS/manifest/content hash и атомарное обновление локального latest pointer.
- [x] Unit tests для скачивания bundle, повреждённых checksum, неподтверждённого URL, повторного bundle и сохранения last-known-good.
- [x] Проведён первичный аудит происхождения и лицензий источников; неподтверждённые feeds оставлены выключенными (см. `source-audit.md`).

## Обязательные условия до объявления v1.0.0

- [x] Зафиксировать границы текущего v1: самостоятельный CLI/Builder, автоматизация обновления routing-data через GitHub Actions, генерация Xray routing JSON и GeoSite/GeoIP, проверка bundle и безопасная подготовка Xray staging. Применение staging к live Xray, backup/reload/rollback и прямое управление 3x-ui API в эту реализацию не входят.
- [ ] Проверить и включить публичные источники для реально используемых внешних категорий `blocked-domains`, `blocked-ipv4` и `blocked-ipv6` (если для категории выбран внешний feed). `blocked`, `private`, `force-vpn` и `force-direct` остаются системными/локальными правилами и не требуют внешних feed. Для каждого включаемого источника подтвердить лицензию, право публичного распространения, коммерческое повторное использование, отсутствие ShareAlike-ограничений и атрибуцию. Непроверенные списки не включать.
- [ ] Провести полный end-to-end прогон обновления routing data с рабочим `config/sources.yaml`: успешная сборка, manifest, GeoSite/GeoIP, checksums и публикация data Release.
- [ ] Проверить негативные сценарии обновления: недоступный источник, пустой/повреждённый список, превышение порога изменений, внешний конфликт и сохранение последнего успешного bundle.
- [ ] Выпустить тестовый prerelease через tag-triggered Release workflow, скачать реальные архивы, проверить опубликованный `SHA256SUMS` и запустить готовые бинарные файлы на целевых ОС.
- [x] Сверить README, документацию установки, ограничения DNS, источники данных и deployment safety с фактическим поведением CLI.
- [ ] Закрыть требование интеграции с Xray/3x-ui: сейчас есть генерация Xray routing fragment и проверенный staging, но нет прямого API-адаптера 3x-ui и автоматического переключения production-конфигурации.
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
- `prepare-xray` создаёт и проверяет staging, но не делает backup, live switch, reload/restart или автоматический rollback.
- SHA256SUMS защищает от незаметного повреждения, но не заменяет подпись релиза и provenance/SBOM.

## Решение о выпуске

Не создавать тег `v1.0.0`, пока обязательные условия выше не выполнены или пока владелец проекта явно не сузит публичное обещание релиза до уже реализованного набора возможностей. Нельзя описывать ручные операции как автоматические.
