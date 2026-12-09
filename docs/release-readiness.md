# Контрольный список первого стабильного релиза

Этот документ отделяет готовность исходного кода от готовности публичного продукта и данных маршрутизации. Успешный CI подтверждает только конкретные проверенные сценарии и не означает, что RouteWeaver готов автоматически управлять любым production Xray.

## Уже подтверждено

- [x] Публичный репозиторий и лицензия Apache-2.0.
- [x] Go unit tests, vet и build в GitHub Actions.
- [x] Проверка workflow-файлов через actionlint.
- [x] Проверка сгенерированного routing JSON реальным Xray-core v26.11.9.
- [x] End-to-end проверка prepare-xray на тестовой конфигурации и GeoData.
- [x] Проверка bundle с обоими GeoData-файлами, IP-only и domain-only; staging копирует только присутствующие assets.
- [x] Live routing integration через SOCKS5 на Xray-core v26.11.9: BLOCK, PRIVATE, Force VPN, Force Direct, географические правила, домены, IPv4 и IPv6.
- [x] TCP и UDP/443 routing assertions; недоступный VPN SOCKS endpoint не должен приводить к DIRECT fallback.
- [x] DNS UDP/TCP/DoH/DoT через локальные контролируемые upstream и TLS SNI/HTTP Host sniffing.
- [x] Сборка CLI для Windows amd64/arm64 и macOS/Linux amd64/arm64 в CI.
- [x] Проверки качества источников, rejected-entry limits и last-known-good.
- [x] Manifest сохраняет provenance и evidence прав на feed data.
- [x] Downloader проверяет GitHub Release assets, SHA256SUMS, manifest и content-addressed bundle; обновление latest pointer атомарно.
- [x] Publisher routing-data Release выполняет draft → upload → publish → read-back verification; поведенческие тесты используют fake gh.
- [x] Raw upstream snapshots не попадают в публичные workflow artifacts или Releases.
- [x] Guarded Xray activation для Linux/systemd: transaction journal, backup config+GeoData, service checks, rollback/recovery и опциональные HTTPS/TCP probes через loopback SOCKS5.
- [x] 3x-ui read-only inspection/diagnostics, preview и offline validation.
- [x] Экспериментальный guarded apply-3xui с backup, read-after-write, runtime checks и route baseline assertions.
- [x] Isolated real-panel E2E на 3x-ui 3.12.0 + Xray-core 26.11.9, включая негативный rollback сценарий.
- [x] CLI update-check: latest stable Release, SemVer и наличие platform archive + SHA256SUMS.
- [x] CLI self-update для Linux/macOS: HTTPS download, asset size checks, SHA256SUMS verification, безопасное извлечение ожидаемого бинарного файла, atomic replacement и сохранение предыдущей версии.
- [x] CLI rollback-self-update: атомарное восстановление предыдущего бинарного файла.
- [x] Unit tests updater: успешная установка/rollback, checksum mismatch, duplicate/missing checksum, path traversal, symlink/special archive entries, symlink executable, сохранение существующего backup и platform guards.

## Обязательные условия до объявления v1.0.0

- [x] Зафиксировать границы v1: самостоятельный CLI/Builder, routing-data automation, Xray routing JSON и GeoSite/GeoIP, bundle verification, безопасная подготовка staging, ограниченный Linux/systemd guarded activation и экспериментальный 3x-ui apply.
- [ ] Подтвердить права на публичное распространение и коммерческое использование каждого production feed; неподтверждённые источники не включать.
- [ ] Подготовить рабочий production config/sources.yaml только из допущенных источников.
- [ ] Провести полный end-to-end routing-data цикл: сборка, manifest, checksums, публикация Release, скачивание конечным CLI и повторная проверка.
- [ ] Проверить негативные сценарии обновления: недоступный источник, пустой/повреждённый список, превышение quality thresholds, конфликт и сохранение LKG.
- [ ] Подготовить и проверить тестовый prerelease CLI: реальные опубликованные архивы, SHA256SUMS и запуск на целевых ОС.
- [ ] Проверить clean install и обновление/rollback на поддерживаемых Linux, macOS и Windows.
- [ ] Реализовать отдельный Windows self-update helper и проверить его lifecycle/E2E; пока Windows self-update намеренно отказывает и поддерживается ручная установка.
- [ ] Усилить provenance CLI releases: подпись/attestation и проверяемый источник доверия. SHA256SUMS из того же Release обнаруживает повреждение, но не аутентифицирует издателя.
- [ ] Закрыть production-интеграцию Xray/3x-ui: расширить deployment matrix, проверить реальные DIRECT/VPN egress, DNS, DNS leaks и QUIC; сохранить безопасный отказ при несовместимых unmanaged rules.
- [ ] Реализовать полный DNS policy/config generation либо явно ограничить v1 обещание текущими DNS routing capabilities.
- [ ] Проверить публичные DNS upstream, DoQ, реальный QUIC handshake и внешнее поведение IPOnDemand.
- [ ] Проверить отсутствие секретов, непроверенных сторонних данных и файлов рабочего состояния в Release.
- [ ] Только после прохождения обязательных критериев создать стабильный тег v1.0.0.

## Текущие ограничения

- В репозитории нет допущенного рабочего config/sources.yaml; scheduled data workflow безопасно пропускает сборку без него.
- Реальный routing-data Release ещё не опубликован. Downloader и publisher проверены на синтетических fixtures, но не на реальном production bundle.
- Self-update работает только на Linux/macOS. Windows 10/11 пока использует ручное обновление до появления отдельного helper process и E2E.
- SHA256SUMS загружается с того же GitHub Release, что и архив; это не подпись издателя и не независимая attestation.
- RouteWeaver не генерирует полный DNS-блок Xray и не заменяет DNS-сервер.
- Обычный Xray guarded activation ограничен Linux/systemd. Не закрыты другие init systems/OS, отдельные service user/group сценарии, backup systemd unit и Xray binary, а также полные DNS/QUIC/egress проверки.
- 3x-ui apply остаётся экспериментальным: E2E подтверждён только на 3x-ui 3.12.0 + Xray-core 26.11.9. API не предоставляет compare-and-swap; неизвестные/unmanaged rules нельзя автоматически удалять или переписывать.
- routeTest и локальный traffic harness подтверждают выбор outbound в проверенных сценариях, но не заменяют внешнюю доставку трафика, проверку публичного IP, DNS leaks, QUIC handshake или throughput.

## Последняя проверка GitHub

Проверенный checkpoint ветки `release/v1.0.0-prep`: `8bba2f76fcdf7f4aa2b2cce93ffda8d1db5f1dc502d72ba81dd6945a40eed86f`.

Для этого commit GitHub Actions завершились успешно:
- Go Test run #1219: Go tests, vet, build, CLI smoke, Xray-core routing validation, prepare-xray integration и cross-platform release packaging;
- Windows tests в составе Go Test run #1219: tests, vet, build и Windows CLI smoke;
- Antifilter read-only audit run #490;
- isolated 3x-ui E2E run #358: pinned 3x-ui 3.12.0 + Xray-core 26.11.9, включая сборку панели, настройку disposable instance, live panel API, guarded apply и active Xray routing assertions.

Результаты подтверждают только указанные CI-сценарии. Они **не** подтверждают Windows self-update helper, установку/обновление/rollback реальных опубликованных CLI archives, полный routing-data Release lifecycle на опубликованном bundle, права на распространение внешних feeds, реальные внешние DIRECT/VPN egress, DNS leak, QUIC handshake или production deployment matrix.

Windows self-update остаётся незавершённым: текущая реализация намеренно отказывает на Windows, пока не появятся отдельный helper executable, lifecycle tests и Windows E2E. Внешние feeds остаются выключенными до подтверждения прав на распространение. Реальный routing-data Release не опубликован; publisher/downloader пока проверены на synthetic fixtures. DNS generation и внешние DNS/QUIC/egress проверки остаются ограниченными. 3x-ui apply остаётся экспериментальным и подтверждён только на одной закреплённой версии панели и Xray-core.

PR #1 остаётся открытым и не слитым; `main` не изменялась. Stable Release и production deployment не выполнялись.

## Решение о выпуске

Не создавать тег v1.0.0, пока обязательные условия выше не выполнены или владелец проекта явно не пересмотрел публичное обещание релиза. Нельзя описывать ручные операции или ограниченные тестовые сценарии как полностью автоматические production-возможности.
