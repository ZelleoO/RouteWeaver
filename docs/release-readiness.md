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
- [x] DNS UDP/TCP/DoH через локальные контролируемые upstream и TLS SNI/HTTP Host sniffing.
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
- [x] Windows self-update через отдельный `routeweaver-update-helper.exe`: readiness handshake, ожидание завершения родительского процесса, staged SHA-256 verification, backup и failed-version preservation.
- [x] Linux CLI executable lifecycle: обновление собранного бинарника из synthetic Release fixture, запуск новой версии и rollback отдельной командой CLI.
- [x] Windows production updater lifecycle E2E: `updater.Install` и `updater.Rollback` заменяют реально запущенный/заблокированный executable.
- [x] Synthetic routing-data Release lifecycle: реальный publisher script → fake GitHub CLI → production downloader → repeat update → corrupted update rejected with LKG preserved.
- [x] Unit tests updater: успешная установка/rollback, checksum mismatch, duplicate/missing checksum, path traversal, symlink/special archive entries, symlink executable, сохранение существующего backup и platform guards.

## Обязательные условия до объявления v1.0.0

- [x] Зафиксировать границы v1: самостоятельный CLI/Builder, routing-data automation, Xray routing JSON и GeoSite/GeoIP, bundle verification, безопасная подготовка staging, ограниченный Linux/systemd guarded activation и экспериментальный 3x-ui apply.
- [ ] Подтвердить права на публичное распространение и коммерческое использование каждого production feed; неподтверждённые источники не включать.
- [ ] Подготовить рабочий production config/sources.yaml только из допущенных источников.
- [ ] Провести полный production end-to-end routing-data цикл на разрешённых feeds: сборка, manifest, checksums, публикация реального GitHub Release, скачивание конечным CLI, повторное обновление и failure/LKG recovery. Synthetic lifecycle test уже проходит, но не заменяет production Release.
- [ ] Проверить негативные сценарии обновления: недоступный источник, пустой/повреждённый список, превышение quality thresholds, конфликт и сохранение LKG.
- [ ] Подготовить и проверить тестовый prerelease CLI: реальные опубликованные архивы, SHA256SUMS и запуск на целевых ОС. Добавлен post-publish workflow `.github/workflows/release-smoke.yml`: он проверяет шесть нативных platform archives, checksum, GitHub provenance attestation и запуск CLI; результат появится только после публикации prerelease.
- [ ] Проверить clean install и обновление/rollback на реальных опубликованных prerelease archives и чистых Linux/macOS/Windows системах.
- [x] Реализовать отдельный Windows self-update helper и проверить production updater.Install/updater.Rollback lifecycle на реально запущенном executable.
- [x] Release workflow публикует GitHub build provenance attestations для архивов и SHA256SUMS и проверяет их перед публикацией; SemVer tags с prerelease suffix автоматически публикуются как GitHub Pre-release.
- [ ] Добавить самостоятельную проверку attestation в CLI updater: сейчас updater проверяет SHA256SUMS из того же Release, но не проверяет provenance bundle автоматически.
- [ ] Закрыть production-интеграцию Xray/3x-ui: расширить deployment matrix, проверить реальные DIRECT/VPN egress, DNS, DNS leaks и QUIC; сохранить безопасный отказ при несовместимых unmanaged rules.
- [x] Реализовать ограниченный Xray DNS policy/config generation: UDP/TCP/DoH upstream, inboundTag routing через DIRECT/VPN, явный guard существующего DNS block и fail-closed system-DNS fallback. DoT не поддерживается Xray-core 26.11.9, DoQ local mode обходит routing; оба режима исключены из v1. 3x-ui preview fail-closed для DNS-enabled fragments.
- [ ] Проверить доступность публичных DNS upstream, DNS leaks, реальный QUIC handshake и внешнее поведение IPOnDemand. DoQ intentionally unsupported in routed DNS policy.
- [ ] Проверить отсутствие секретов, непроверенных сторонних данных и файлов рабочего состояния в Release.
- [ ] Только после прохождения обязательных критериев создать стабильный тег v1.0.0.

## Текущие ограничения

- В репозитории нет допущенного рабочего config/sources.yaml; scheduled data workflow безопасно пропускает сборку без него.
- Реальный routing-data Release ещё не опубликован. Publisher/downloader прошли воспроизводимый synthetic lifecycle, включая repeat update и LKG recovery, но production bundle на разрешённых feeds ещё не проверен.
- Windows self-update поддерживается через helper; helper должен находиться рядом с CLI. Старые установки без helper требуют однократного ручного обновления полным каталогом. Linux и Windows updater lifecycle E2E прошли; macOS lifecycle CI пока queued.
- Реальные опубликованные prerelease CLI archives и clean-machine install/update/rollback ещё не проверены. Post-publish smoke workflow создан, но ещё не запускался: в репозитории пока нет prerelease CLI Release.
- SHA256SUMS загружается с того же GitHub Release, что и архив; это не подпись издателя и не независимая attestation.
- RouteWeaver генерирует optional Xray DNS block для UDP/TCP/DoH и маршрутизирует встроенный Xray DNS resolver через выбранный outbound. DoT не поддерживается закреплённым Xray-core, DoQ local mode обходит routing; оба исключены из v1. Это не перехватывает автоматически все DNS-запросы приложений. 3x-ui preview/apply отклоняет DNS-enabled fragments, чтобы не потерять DNS настройки молча.
- Обычный Xray guarded activation ограничен Linux/systemd. Не закрыты другие init systems/OS, отдельные service user/group сценарии, backup systemd unit и Xray binary, а также полные DNS/QUIC/egress проверки.
- 3x-ui apply остаётся экспериментальным: E2E подтверждён только на 3x-ui 3.12.0 + Xray-core 26.11.9. API не предоставляет compare-and-swap; неизвестные/unmanaged rules нельзя автоматически удалять или переписывать.
- routeTest и локальный traffic harness подтверждают выбор outbound в проверенных сценариях, но не заменяют внешнюю доставку трафика, проверку публичного IP, DNS leaks, QUIC handshake или throughput.

## Последняя проверка GitHub

Проверенный кодовый checkpoint ветки `release/v1.0.0-prep`: `319a5c2867c0cec3051380ff843564fe260934ed1638226a4e3f814a305fac6c`.

Для этого checkpoint GitHub Actions:
- Go Test push run #1373: Linux Test SUCCESS, включая actionlint 1.7.12, synthetic routing-data Release lifecycle runner, Go tests/vet/build, Xray-core routing validation, prepare-xray integration, cross-platform packaging и bash syntax check network acceptance script.
- Windows tests в Go Test push run #1373: SUCCESS, включая production updater helper lifecycle E2E.
- Antifilter read-only audit run #563: SUCCESS; это не является разрешением на распространение данных.
- macOS updater lifecycle: job был автоматически CANCELLED до назначения runner (runner_name пуст, ни одного шага и логов нет); runtime result не подтверждён. Это совпадает с публично описанной проблемой GitHub-hosted macOS runner provisioning/capacity, а не с падением теста: https://github.com/actions/runner/issues/4833 и https://docs.github.com/en/actions/reference/runners/github-hosted-runners.
- 3x-ui isolated E2E #456: SUCCESS на 3x-ui 3.12.0 + Xray-core 26.11.9 с DNS-free fixture; повторный run #462 на этом checkpoint выполняется отдельно.
- DoH integration в локальном Xray harness подтверждает фактический запрос к DoH upstream. DoT fixture удалён как неподдерживаемый scheme pinned Xray-core 26.11.9.
- Release workflow содержит SemVer tag validation, автоматический prerelease flag для suffix tags, pinned GitHub build provenance attestation action и проверку attestation перед публикацией. Runtime release-tag test ещё не выполнялся.

Эти результаты подтверждают synthetic updater/release fixtures и конкретные CI-сценарии. Они не подтверждают реальные опубликованные prerelease CLI archives, production routing-data Release, права на распространение feeds, внешние DIRECT/VPN egress, DNS leak или QUIC handshake.

Production feeds остаются выключенными до подтверждения прав на распространение. Реальный routing-data Release не опубликован. External network acceptance script подготовлен и проверен на shell syntax, но не выполнен на production VPN endpoints. macOS runtime updater test остаётся заблокированным назначением hosted runner; смена macos-15 на macos-26 не устранила инфраструктурную проблему. CLI updater проверяет SHA256SUMS, но ещё не проверяет build provenance attestation самостоятельно.

PR #1 остаётся открытым и не слитым; `main` не изменялась. Stable Release и production deployment не выполнялись.

## Post-publish CLI archive verification

Добавлен `.github/workflows/release-smoke.yml`, запускающийся на событии `release.published`. Matrix включает все шесть нативных целей: Linux amd64/arm64, Windows amd64/arm64, macOS Intel/Apple Silicon. На каждой цели workflow скачивает соответствующий архив и `SHA256SUMS`, сверяет точный digest, проверяет GitHub build provenance через `gh attestation verify`, распаковывает архив и запускает опубликованный CLI. Windows дополнительно проверяет наличие `routeweaver-update-helper.exe`. Документация установки обновлена.

Это автоматизация для будущего prerelease, а не уже полученный результат: пока release tag не опубликован, workflow не выполнялся. Smoke test проверит опубликованные архивы и provenance, но не заменит отдельный clean-machine update/rollback acceptance.

## Решение о выпуске

Не создавать тег v1.0.0, пока обязательные условия выше не выполнены или владелец проекта явно не пересмотрел публичное обещание релиза. Нельзя описывать ручные операции или ограниченные тестовые сценарии как полностью автоматические production-возможности.
