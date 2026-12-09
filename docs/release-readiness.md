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
- [ ] Подготовить и проверить тестовый prerelease CLI: реальные опубликованные архивы, SHA256SUMS и запуск на целевых ОС.
- [ ] Проверить clean install и обновление/rollback на реальных опубликованных prerelease archives и чистых Linux/macOS/Windows системах.
- [x] Реализовать отдельный Windows self-update helper и проверить production updater.Install/updater.Rollback lifecycle на реально запущенном executable.
- [ ] Усилить provenance CLI releases: подпись/attestation и проверяемый источник доверия. SHA256SUMS из того же Release обнаруживает повреждение, но не аутентифицирует издателя.
- [ ] Закрыть production-интеграцию Xray/3x-ui: расширить deployment matrix, проверить реальные DIRECT/VPN egress, DNS, DNS leaks и QUIC; сохранить безопасный отказ при несовместимых unmanaged rules.
- [ ] Реализовать полный DNS policy/config generation либо явно ограничить v1 обещание текущими DNS routing capabilities.
- [ ] Проверить публичные DNS upstream, DoQ, реальный QUIC handshake и внешнее поведение IPOnDemand.
- [ ] Проверить отсутствие секретов, непроверенных сторонних данных и файлов рабочего состояния в Release.
- [ ] Только после прохождения обязательных критериев создать стабильный тег v1.0.0.

## Текущие ограничения

- В репозитории нет допущенного рабочего config/sources.yaml; scheduled data workflow безопасно пропускает сборку без него.
- Реальный routing-data Release ещё не опубликован. Publisher/downloader прошли воспроизводимый synthetic lifecycle, включая repeat update и LKG recovery, но production bundle на разрешённых feeds ещё не проверен.
- Windows self-update поддерживается через helper; helper должен находиться рядом с CLI. Старые установки без helper требуют однократного ручного обновления полным каталогом. Linux и Windows updater lifecycle E2E прошли; macOS lifecycle CI пока queued.
- Реальные опубликованные prerelease CLI archives и clean-machine install/update/rollback ещё не проверены.
- SHA256SUMS загружается с того же GitHub Release, что и архив; это не подпись издателя и не независимая attestation.
- RouteWeaver не генерирует полный DNS-блок Xray и не заменяет DNS-сервер.
- Обычный Xray guarded activation ограничен Linux/systemd. Не закрыты другие init systems/OS, отдельные service user/group сценарии, backup systemd unit и Xray binary, а также полные DNS/QUIC/egress проверки.
- 3x-ui apply остаётся экспериментальным: E2E подтверждён только на 3x-ui 3.12.0 + Xray-core 26.11.9. API не предоставляет compare-and-swap; неизвестные/unmanaged rules нельзя автоматически удалять или переписывать.
- routeTest и локальный traffic harness подтверждают выбор outbound в проверенных сценариях, но не заменяют внешнюю доставку трафика, проверку публичного IP, DNS leaks, QUIC handshake или throughput.

## Последняя проверка GitHub

Проверенный HEAD ветки `release/v1.0.0-prep`: `9f3a51127b679caaf24e046adfe0bbf5947d802d300c3ddfceadea3c74d079d5`.

Для этого HEAD GitHub Actions:
- Go Test push run #1317: Linux Test job SUCCESS, включая actionlint, publisher behavior tests, Go tests/vet/build, CLI smoke, Xray-core routing validation, prepare-xray integration и cross-platform release packaging.
- Windows tests в Go Test push run #1317: SUCCESS, включая Go tests/vet/build, CLI smoke и `scripts/test_windows_updater.ps1`. Скрипт вызывает production `updater.Install`/`updater.Rollback`, заменяет реально запущенный executable и проверяет восстановление предыдущей версии.
- Antifilter read-only audit в Go Test push run #1317: SUCCESS; это технический аудит, не разрешение на распространение данных.
- macOS updater lifecycle job в Go Test push run #1317: QUEUED на момент проверки; не считать успешным до завершения.
- PR Go Test run #1318: QUEUED на момент проверки.
- PR 3x-ui isolated E2E run #421: SUCCESS, pinned 3x-ui 3.12.0 + Xray-core 26.11.9, включая live panel API, guarded apply и active routing assertions.
- PR Antifilter parser audit run #535: SUCCESS.

### Реализованные lifecycle-проверки

- Windows helper использует отдельный процесс, readiness handshake, ожидание завершения родительского процесса, проверку SHA-256 staged binary, backup `.previous`, сохранение заменённой версии в `.failed` при rollback и result JSON.
- Windows E2E проверяет замену реально запущенного/заблокированного executable через production updater API.
- Linux integration test собирает две реальные версии CLI, обновляет бинарник через synthetic Release fixture, запускает новую версию, вызывает CLI rollback и проверяет восстановление старой версии.
- Synthetic routing-data Release lifecycle проходит через production publisher script (fake `gh`), production downloader, повторное обновление и отказ от повреждённого нового Release с сохранением LKG.

Эти тесты не равны проверке реальных опубликованных prerelease archives или production routing-data Release.

## Открытые release gates

- Подтвердить права на публичное распространение и коммерческое использование каждого production feed; неподтверждённые источники не включать.
- Подготовить рабочий production `config/sources.yaml` только из допущенных источников.
- Провести routing-data Release lifecycle на реальных разрешённых данных, включая повторное обновление и LKG recovery.
- Проверить clean install/update/rollback на реальных prerelease archives для Linux, macOS и Windows.
- Дождаться успешного macOS updater lifecycle CI.
- Усилить provenance CLI releases независимой подписью/attestation; SHA256SUMS из того же Release не аутентифицирует издателя.
- Закрыть реальные DIRECT/VPN egress, внешний IP, DNS leak, публичные DNS upstream, DoQ и QUIC handshake.
- Реализовать DNS policy/config generation либо явно ограничить v1 обещания.
- Расширить Xray deployment matrix и 3x-ui/Xray compatibility; сохранить экспериментальный статус 3x-ui apply вне подтверждённой версии.
- Проверить отсутствие секретов, непроверенных сторонних данных и файлов рабочего состояния в Release.

Production feeds остаются выключенными; реальный routing-data Release не опубликован. RouteWeaver не генерирует полный DNS-блок Xray и не заменяет DNS-сервер. Обычный Xray guarded activation подтверждён только для Linux/systemd. 3x-ui apply подтверждён E2E только на 3x-ui 3.12.0 + Xray-core 26.11.9; API не предоставляет compare-and-swap и неизвестные unmanaged rules нельзя автоматически переписывать.

PR #1 остаётся открытым и не слитым; `main` не изменялась. Stable Release и production deployment не выполнялись.

## Решение о выпуске

Не создавать тег v1.0.0, пока обязательные условия выше не выполнены или владелец проекта явно не пересмотрел публичное обещание релиза. Нельзя описывать ручные операции или ограниченные тестовые сценарии как полностью автоматические production-возможности.
