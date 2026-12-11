# Контрольный список первого стабильного релиза

Этот документ отделяет готовность исходного кода от готовности публичного продукта и данных маршрутизации. Успешный CI подтверждает только конкретные проверенные сценарии и не означает, что RouteWeaver готов автоматически управлять любым production Xray.

## Current exact-head checkpoint — 2026-12-11 · PR #4 HEAD `80b7f6c`

- [Paired updater integration run 48773466120](https://github.com/ZelleoO/RouteWeaver/actions/runs/48773466120): Linux and Windows jobs SUCCESS. Includes full Go tests, vet, updater smoke, paired/legacy crash matrix, SHA-256 + GitHub attestations, and published RC.2 → RC.4 Windows amd64 install + rollback with exact pair restoration and backup cleanup.
- [3x-ui isolated E2E run 48773473578](https://github.com/ZelleoO/RouteWeaver/actions/runs/48773473578): SUCCESS on this exact head; pinned 3x-ui 3.12.0 + Xray-core 26.11.9, disposable panel, guarded Apply and active Xray route assertions.
- Windows backup confidentiality: parent directory DACL must be protected from inheritance; actual file DACL is independently validated. Native negative tests reject unprotected child directories, broad parent ACEs and direct Everyone read ACEs.
- PR #4 remains Draft/open/unmerged; `main` unchanged. No new tags/releases or production deployment.

**Readiness estimate (conservative):** engineering v1 — 77%; public stable readiness — 59%. The small increase reflects confirmed Windows published updater acceptance and native Windows backup DACL enforcement. Production feeds/licensing, real routing-data Release, real DIRECT/VPN egress/DNS/QUIC, multi-OS/architecture acceptance and independent review remain open; this is not a stable-release approval.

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
- [x] Windows updater lifecycle E2E: production install/rollback implementation replaces a running/locked executable; deterministic tests inject a test-only provenance verifier because no RouteWeaver public Release exists yet.
- [x] Synthetic routing-data Release lifecycle: реальный publisher script → fake GitHub CLI → production downloader → repeat update → corrupted update rejected with LKG preserved.
- [x] Unit tests updater: успешная установка/rollback, checksum mismatch, duplicate/missing checksum, path traversal, symlink/special archive entries, symlink executable, сохранение существующего backup и platform guards.

## Обязательные условия до объявления v1.0.0

- [x] Зафиксировать границы v1: самостоятельный CLI/Builder, routing-data automation, Xray routing JSON и GeoSite/GeoIP, bundle verification, безопасная подготовка staging, ограниченный Linux/systemd guarded activation и экспериментальный 3x-ui apply.
- [ ] Подтвердить права на публичное распространение и коммерческое использование каждого production feed; неподтверждённые источники не включать.
- [ ] Подготовить рабочий production config/sources.yaml только из допущенных источников.
- [ ] Провести полный production end-to-end routing-data цикл на разрешённых feeds: сборка, manifest, checksums, публикация реального GitHub Release, скачивание конечным CLI, повторное обновление и failure/LKG recovery. Synthetic lifecycle test уже проходит, но не заменяет production Release.
- [ ] Проверить негативные сценарии обновления: недоступный источник, пустой/повреждённый список, превышение quality thresholds, конфликт и сохранение LKG.
- [x] Проверить реальные опубликованные Windows amd64 prerelease archives RC.2 → RC.4: exact SHA256SUMS, GitHub build provenance attestations, production paired install, backup retention и rollback прошли на clean GitHub-hosted Windows runner. Release workflow `.github/workflows/release.yml` также содержит native и post-publish smoke для шести platform targets; полный post-publish matrix на всех ОС/архитектурах ещё требует отдельного запуска.
- [x] Windows 3x-ui backup confidentiality: native validation of the protected parent-directory DACL and actual backup-file DACL; broad parent/file ACEs and unprotected inherited child directories fail closed. Exact-head Windows tests and updater acceptance passed in [run 48773466120](https://github.com/ZelleoO/RouteWeaver/actions/runs/48773466120).
- [ ] Проверить clean install и опубликованный update/rollback на Linux/macOS, а также user-hardware Windows 10/11 и Windows arm64. Windows amd64 published RC.2 → RC.4 update/rollback уже PASS.
- [x] Реализовать отдельный Windows self-update helper и проверить production updater.Install/updater.Rollback lifecycle на реально запущенном executable.
- [x] Release workflow публикует GitHub build provenance attestations для архивов и SHA256SUMS и проверяет их перед публикацией; SemVer tags с prerelease suffix автоматически публикуются как GitHub Pre-release.
- [x] Реализовать самостоятельную проверку GitHub build provenance в CLI updater: exact archive SHA-256, GitHub-specific TUF trust root, RFC 3161 signed timestamp, exact GitHub OIDC workflow identity, SLSA v1 repository/ref/commit/builder/run claims; missing or invalid provenance fails closed.
- [x] Завершить CI acceptance для GitHub TUF integration test и получить зелёные Linux/Windows/macOS/3x-ui jobs на одном commit. Подтверждено на HEAD `3268827` (push Go Test run 48505062102 + 3x-ui E2E run 48505073322).
- [x] Выполнить self-update acceptance на существующих опубликованных RouteWeaver prerelease RC.2/RC.4 с реальной tag-specific attestation (Windows amd64). Не создавать дополнительные теги/релизы только ради теста.
- [ ] Закрыть production-интеграцию Xray/3x-ui: расширить deployment matrix, проверить реальные DIRECT/VPN egress, DNS, DNS leaks и QUIC; сохранить безопасный отказ при несовместимых unmanaged rules.
- [x] Реализовать ограниченный Xray DNS policy/config generation: UDP/TCP/DoH upstream, inboundTag routing через DIRECT/VPN, явный guard существующего DNS block и fail-closed system-DNS fallback. DoT не поддерживается Xray-core 26.11.9, DoQ local mode обходит routing; оба режима исключены из v1. 3x-ui preview fail-closed для DNS-enabled fragments.
- [ ] Проверить доступность публичных DNS upstream, DNS leaks, реальный QUIC handshake и внешнее поведение IPOnDemand. DoQ intentionally unsupported in routed DNS policy.
- [ ] Проверить отсутствие секретов, непроверенных сторонних данных и файлов рабочего состояния в Release.
- [ ] Только после прохождения обязательных критериев создать стабильный тег v1.0.0.

## Self-update provenance — implementation checkpoint

- Minimum Go version is now 1.27.0 because `sigstore-go v1.4.0` requires it; CI and release builders use Go 1.27.4.
- The GitHub Actions bundle trust domain is not the Sigstore public-good Rekor domain. RouteWeaver uses GitHub's dedicated TUF mirror `https://tuf-repo.github.com`, the embedded GitHub bootstrap root, the current trusted-root target and RFC 3161 signed timestamps.
- GitHub bundle v0.3/SLSA v1 claims are checked against the exact repository, tag/ref, source commit, release workflow path, builder, event and Fulcio certificate extensions. Multi-subject bundles are supported while requiring exactly one matching asset name+digest.
- A separate integration-tagged CI test fetches the live GitHub TUF trusted root and verifies an upstream GitHub SLSA v1 bundle. It is not a RouteWeaver Release.
- The self-update implementation is fail-closed. No stable Release, tag or production deployment has been created.

## Текущие ограничения

- В репозитории нет допущенного рабочего config/sources.yaml; scheduled data workflow безопасно пропускает сборку без него.
- Реальный routing-data Release ещё не опубликован. Publisher/downloader прошли воспроизводимый synthetic lifecycle, включая repeat update и LKG recovery, но production bundle на разрешённых feeds ещё не проверен.
- Windows self-update поддерживается через helper; helper должен находиться рядом с CLI. Старые установки без helper требуют однократного ручного обновления полным каталогом. Linux, Windows и macOS updater lifecycle E2E прошли на PR head d6dfa7c.
- Опубликованные prerelease archives и tag-specific attestations реально проверены для Windows amd64 RC.2 → RC.4, включая production install и rollback. Clean install, user-hardware Windows 10/11, Linux/macOS lifecycle и остальные архитектуры остаются открытыми.
- SHA256SUMS по-прежнему загружается с того же GitHub Release и сам по себе не является подписью издателя. Updater дополнительно проверяет отдельную GitHub build provenance attestation для фактически скачанного архива; RC.2/RC.4 tag-specific provenance проверена в Windows amd64 acceptance.
- RouteWeaver генерирует optional Xray DNS block для UDP/TCP/DoH и маршрутизирует встроенный Xray DNS resolver через выбранный outbound. DoT не поддерживается закреплённым Xray-core, DoQ local mode обходит routing; оба исключены из v1. Это не перехватывает автоматически все DNS-запросы приложений. 3x-ui preview/apply отклоняет DNS-enabled fragments, чтобы не потерять DNS настройки молча.
- Обычный Xray guarded activation ограничен Linux/systemd. Не закрыты другие init systems/OS, отдельные service user/group сценарии, backup systemd unit и Xray binary, а также полные DNS/QUIC/egress проверки.
- 3x-ui apply остаётся экспериментальным: E2E подтверждён только на 3x-ui 3.12.0 + Xray-core 26.11.9. API не предоставляет compare-and-swap; неизвестные/unmanaged rules нельзя автоматически удалять или переписывать.
- routeTest и локальный traffic harness подтверждают выбор outbound в проверенных сценариях, но не заменяют внешнюю доставку трафика, проверку публичного IP, DNS leaks, QUIC handshake или throughput.

## Последняя проверка GitHub — 2026-12-10

На момент этого исторического checkpoint PR #1 head был `d6dfa7ca067d4b99fdc40d5b0f2c382097bbdb8b1c0b75f1e9fbe0535d6ad26c`. Актуальный checkpoint ниже supersedes эту запись. PR #1 открыт, не слит; `main` не изменялась.

### Подтверждённые результаты

- На checkpoint `319a5c2` Go Test run #1373: Linux Test SUCCESS и Windows tests SUCCESS; Antifilter read-only audit SUCCESS; isolated 3x-ui E2E #456 SUCCESS на 3x-ui 3.12.0 + Xray-core 26.11.9.
- На более позднем checkpoint `f6fc358` macOS updater lifecycle job #1384 завершился SUCCESS после повторного запуска; Antifilter Go parser audit #568 завершился SUCCESS. Это подтверждает macOS executable update/rollback тест на соответствующем кодовом состоянии.
- GitHub-hosted macOS runner ранее отменял job до назначения runner (без шагов и логов). Публично описана такая проблема provisioning/capacity: https://github.com/actions/runner/issues/4833. Один повторный запуск в итоге прошёл; это инфраструктурная нестабильность, а не ошибка теста.
- На последующих commit pushes часть Linux/Windows/3x-ui jobs была отменена concurrency при появлении более новых commits. Отмена не является ни pass, ни code failure. Полный набор CI для текущего PR head `8ef5c476` ещё нужно получить.

### Новая автоматизация

- Добавлены pre-publish `native-smoke` и post-publish smoke jobs в `.github/workflows/release.yml`: они проверяют шесть целей Linux/Windows/macOS amd64/arm64, checksum, GitHub build provenance и запуск CLI; Windows дополнительно проверяет helper executable.
- Обновлена `docs/release-install.md` с описанием post-publish smoke.
- `scripts/network_acceptance.sh` дополнен опциональной VPN outage fail-closed проверкой. Она принимает только HTTPS probe URL и считает ожидаемыми только connection refused/unreachable (curl 7) или timeout (curl 28); DNS/TLS/прочие ошибки считаются inconclusive. Инструкция обновлена.

Pre-publish native-smoke и post-publish release-smoke ещё не выполнялись на настоящем tag/Release: реального prerelease CLI Release пока нет. Network acceptance script синтаксически проверяется в CI, но не запускался на контролируемых DIRECT/VPN endpoints.

### Оставшиеся release blockers

- Production feeds не допущены: Antifilter parser технически проходит malformed-entry budget, но domain-scope quality gate выявил 8 single-label и 7 PSL boundary rules. Feed остаётся REVIEW REQUIRED и выключен. Ни один владелец источника не подтвердил публичную перепубликацию данных.
- Рабочий `config/sources.yaml` и реальный production routing-data Release не созданы. Synthetic publisher → downloader → repeat update → corrupted update/LKG recovery lifecycle проверяется CI, но не заменяет production bundle на разрешённых feeds.
- Реальные опубликованные prerelease CLI archives и clean-machine install/update/rollback на Linux/macOS/Windows ещё не проверены. Post-publish smoke workflow ожидает первый prerelease.
- CLI updater implements standalone GitHub provenance verification with GitHub TUF and RFC 3161 timestamps. Live TUF bootstrap/current-root integration passed on HEAD `9eb433b`; acceptance against a RouteWeaver-produced tag-specific attestation still awaits an explicitly authorized prerelease.
- DNS policy/config generation ограничена UDP/TCP/DoH upstream для встроенного Xray resolver. DoT не поддерживается pinned Xray-core 26.11.9; DoQ `quic+local` обходит routing и исключён. Это не перехватывает автоматически все DNS-запросы приложений.
- Реальные DIRECT/VPN egress, public IP, DNS leak, QUIC/HTTP3 handshake и VPN-outage fail-closed проверки требуют контролируемой инфраструктуры и пока не выполнены.
- Обычный Xray guarded activation ограничен Linux/systemd. Не закрыты другие init systems/OS, service user/group, backup unit/binary и полная traffic matrix.
- 3x-ui apply остаётся экспериментальным: E2E подтверждён только на 3x-ui 3.12.0 + Xray-core 26.11.9; API не предоставляет compare-and-swap, unmanaged rules автоматически не переписываются.

PR #1 остаётся открытым и не слитым; `main` не изменялась. Stable Release и production deployment не выполнялись.

## Решение о выпуске

Не создавать тег v1.0.0, пока обязательные условия выше не выполнены или владелец проекта явно не пересмотрел публичное обещание релиза. Нельзя описывать ручные операции или ограниченные тестовые сценарии как полностью автоматические production-возможности.

## Historical checkpoint — 2026-12-10, HEAD 9eb433b

Канонический PR #1 head на момент проверки: `9eb433b0e8161b4592f2ef86809e0f962c89c899b89c9b8620bbfce1ff8d0987`, ветка `release/v1.0.0-prep`; PR открыт, не слит, `main` не менялась.

- Go Test run [48503377959](https://github.com/ZelleoO/RouteWeaver/actions/runs/48503377959): Linux Test SUCCESS, включая Go tests, live GitHub TUF/SLSA v1 verification, vet, CLI smoke, Xray-core 26.11.9 validation, prepare-xray full/domain-only/IP-only E2E и cross-platform release build/packaging smoke (linux/amd64+arm64, windows/amd64+arm64, darwin/amd64+arm64). Windows tests SUCCESS, включая updater helper build and Windows CLI smoke. Antifilter read-only audit SUCCESS.
- Отдельный [3x-ui E2E run 48503378050](https://github.com/ZelleoO/RouteWeaver/actions/runs/48503378050) SUCCESS: pinned 3x-ui 3.12.0 + Xray-core 26.11.9, API write/read-back, guarded apply, active route assertions и негативный rollback.
- macOS updater lifecycle job [149003139821](https://github.com/ZelleoO/RouteWeaver/actions/runs/48503377959/job/149003139821) всё ещё QUEUED, runner_id=0, без шагов и логов. Это runner provisioning/capacity, не тестовый pass и пока не code failure. Полный CI acceptance на одном HEAD остаётся незакрытым до завершения job.
- В Linux CI успешно прошли shell syntax и deterministic fixture tests для `scripts/network_acceptance.sh`. Они используют fake curl/dig и **не** доказывают реальный egress/DNS/QUIC.
- Manual external acceptance matrix подготовлена: HTTPS public IP; DNS UDP/TCP source; DoH; HTTP/3-only QUIC; optional IPv6; optional VPN-outage fail-closed. Для реального запуска требуется контролируемый клиент с Xray TUN/transparent UDP-capable datapath, известные expected DIRECT/VPN egress IP и заранее проверенный Force-VPN endpoint. В текущем CI/agent execution environment нет подключённого такого клиентского datapath или выданных тестовых egress credentials; поэтому внешнюю матрицу не запускали и не подменяли фиктивным тестом.
- Source audit: найден Snyfer CC BY 4.0 data feed с явным коммерческим повторным использованием и attribution; добавлен только disabled candidate `snyfer-risk-domains`. Это risk/threat feed, не RKN/geo-block source; остаются quality, stale-entry и signature verification review. Ruarxive data CC BY 4.0 не подходит как v1 candidate из-за обратной семантики и CC BY-SA 3.0 upstream govdomains component.

Оставшиеся release blockers без изменений: подтверждённые production RKN/foreign-geoblock feeds; production `config/sources.yaml`; реальный routing-data Release lifecycle; настоящие RouteWeaver-tagged prerelease assets и tag-specific provenance acceptance; clean-machine install/update/rollback; внешние DIRECT/VPN egress, DNS leak, QUIC/HTTP3 и VPN outage acceptance; DNS upstream/IPOnDemand; расширенная deployment matrix; release artifact/secrets hygiene.

Не создавать tag/Release, не активировать feeds, не сливать PR и не выполнять production deployment до закрытия gates.

### macOS runner acquisition workaround — 2026-12-10

The macOS updater lifecycle job repeatedly remained queued/cancelled before runner assignment on the `macos-26` label (Apple Silicon arm64; runner_id=0, no steps/logs). GitHub's hosted-runner reference documents `macos-26` as arm64 and `macos-26-intel` as the standard Intel x64 label. The macOS lifecycle job was therefore moved to `macos-26-intel` to avoid depending on the constrained arm64 runner pool while still executing native macOS update/rollback tests. Both Darwin amd64 and arm64 release archives remain cross-built and packaging-smoke-tested on Linux. This changes runner architecture for the native updater lifecycle test, not the product's supported target list. Native macOS updater lifecycle passed on `macos-26-intel` in run 48505062102 on HEAD `3268827`. Darwin arm64 remains covered by cross-build/packaging smoke, not by native updater execution.

## Актуальный release checkpoint — 2026-12-10, HEAD 3268827

Канонический PR #1 head: `326882784cb37940b0ff9835a092c28f04af9a18bc83a13b8303a20c09eda18e`, ветка `release/v1.0.0-prep`; PR открыт, не слит, main не менялась.

- [Go Test push run 48505062102](https://github.com/ZelleoO/RouteWeaver/actions/runs/48505062102) SUCCESS: Linux Test, Windows tests, macOS updater lifecycle и Antifilter read-only audit все SUCCESS на этом HEAD. Linux включал Go tests, live GitHub TUF/SLSA v1 verification, vet, CLI smoke и candidate registry validation, Xray-core 26.11.9 validation, prepare-xray both/domain-only/IP-only E2E и cross-platform release build/packaging smoke для шести targets.
- macOS native lifecycle прошёл на официальном runner label `macos-26-intel`: built CLI executable update + rollback и archive install/backup/rollback tests SUCCESS. Ранее `macos-26` (arm64) job не получал runner; смена на Intel x64 устранила runner acquisition issue. Darwin arm64 по-прежнему cross-build/packaging-tested, но native updater lifecycle на arm64 отдельно не запускался.
- [3x-ui E2E run 48505073322](https://github.com/ZelleoO/RouteWeaver/actions/runs/48505073322) SUCCESS на том же HEAD: pinned 3x-ui 3.12.0, Xray-core 26.11.9, API write/read-back, guarded apply, active route assertions и негативный rollback.
- [Antifilter parser audit run 48505073721](https://github.com/ZelleoO/RouteWeaver/actions/runs/48505073721) SUCCESS; технический audit не является правом на перепубликацию.
- Source candidate Snyfer CC BY 4.0 внесён только в disabled candidates. Quality/stale-entry/signature verification review ещё требуется; не считать production feed approved.
- Fixture tests network acceptance script прошли; реальный external acceptance не запускался. Нужен подключённый Xray TUN/transparent UDP datapath с известными DIRECT/VPN egress IP и контролируемым Force-VPN endpoint.

Оставшиеся release blockers: production RKN/foreign-geoblock feeds с доказанными правами; production `config/sources.yaml`; реальный routing-data Release lifecycle; настоящие RouteWeaver-tagged prerelease assets и tag-specific provenance acceptance; clean-machine install/update/rollback; external DIRECT/VPN egress, DNS leak, QUIC/HTTP3 и VPN outage acceptance; DNS upstream/IPOnDemand; расширенная deployment matrix; release artifact/secrets hygiene.

PR #1 остаётся открытым, не слитым. Не создавать tag/Release, не активировать feeds и не выполнять production deployment до закрытия оставшихся gates.


## Native archive clean-install acceptance — 2026-12-10, HEAD 9b6e3bb

- [Go Test push run 48508238385](https://github.com/ZelleoO/RouteWeaver/actions/runs/48508238385) completed SUCCESS on exact HEAD 9b6e3bb62a7d5cc8106250a836c8fbf2bfd2d35d006bf6d3637c1476542ae4b2.
- The new native archive matrix built a release-shaped archive on the target runner, extracted it into a fresh directory, checked the CLI, docs/config/license/notice files and ran version, validate-config, validate-sources, and validate-lists. Native smoke passed on Linux amd64/arm64, Windows amd64/arm64 and macOS Intel amd64.
- Native updater lifecycle tests passed on Linux, Windows and macOS Intel. The Windows suite also exercises the separate updater helper and locked-executable update/rollback path. macOS Intel native tests cover built CLI update/rollback and archive install/backup/rollback.
- Native macOS ARM64 was attempted using both macos-26 and macos-15 labels, but GitHub did not assign a runner. The ARM64 native matrix job was removed to prevent CI from remaining indefinitely queued. Darwin/arm64 remains cross-built and packaging-smoke-tested; native Apple Silicon execution remains unverified. This is an infrastructure coverage limitation, not a code test failure.
- [3x-ui isolated E2E run 48508245800](https://github.com/ZelleoO/RouteWeaver/actions/runs/48508245800) completed SUCCESS on the same HEAD: pinned 3x-ui 3.12.0 + Xray-core 26.11.9, disposable panel API, guarded apply, active routing assertions and negative rollback.
- Scope boundary: these tests prove native archive construction, clean extraction, CLI startup/validation and updater lifecycle against controlled test releases. They do not prove install/update from a real published RouteWeaver Release, tag-specific SLSA attestation acceptance for an actual RouteWeaver tag, or external network egress/DNS/QUIC behavior. Those gates remain open.
- No stable tag/Release, merge to main, feed activation or production deployment was performed.

## Signed-source ingestion hardening acceptance — 2026-12-10, HEAD 5a74b6e

- Go Test push run [48512478970](https://github.com/ZelleoO/RouteWeaver/actions/runs/48512478970) completed SUCCESS on exact HEAD 5a74b6e40907a8964246c14922b8aaa0313fb79204244c5709804c472860efef. `go test ./...`, `go vet ./...`, build, TUF/SLSA verification, CLI smoke, Xray-core 26.11.9 validation, prepare-xray integration, cross-platform packaging and Windows tests all passed.
- Native archive smoke passed on Linux amd64/arm64, Windows amd64/arm64 and macOS Intel amd64. Native updater lifecycle passed on Linux, Windows and macOS Intel. Native Apple Silicon macOS remains unverified because no ARM64 hosted runner was available.
- External feed audit PR run [48512486937](https://github.com/ZelleoO/RouteWeaver/actions/runs/48512486937) completed SUCCESS on the same HEAD. The live Snyfer audit now invokes RouteWeaver's production `VerifySnyferSignedFeed` function: Ed25519 verification passed against the pinned key (fingerprint `f3b5e19eff6d78e4bf1c878a208a1042e50567d09a11389c48c4ff2f60047971`), version `1796872395`, builtAt `2026-12-10T03:13:15.651Z`, 20,005 domains, matching upstream checksums; parser accepted 20,005/20,005 with zero duplicates/rejections and no single-label/public-suffix/parent-covered child entries.
- Snyfer candidate URL is now signed.json and the disabled candidate pins its Ed25519 key, 48h max age and rollback protection. Runtime ingestion verifies signature before saving the raw snapshot or passing domain entries to the parser. Signature evidence is persisted in snapshot metadata and last-known-good state and bound to the raw envelope SHA-256 and parsed-domain SHA-256.
- Rollback rules: lower versions rejected; equal version accepted only for identical envelope hash; higher version accepted only with the same pinned key and a fresh valid signature. Unsigned or different-key state cannot be used as fallback; key rotation requires an operator-reviewed trust-baseline reset. The local state file is not a tamper-proof monotonic store against a local administrator who can restore an older state directory.
- New unit/schema tests cover tampering, wrong key, malformed/trailing/unknown JSON, stale/future timestamps, canonical ordering, rollback, same-version mutation, key rotation, state persistence and fail-closed fallback. The full Go test suite passed.
- The Snyfer feed remains DISABLED: its signed envelope provides only global builtAt, not per-domain timestamps, so per-record staleness and false-positive rates remain unknown. Antifilter also remains disabled/unapproved because public redistribution rights are not sufficiently established. Runtime cryptographic verification does not itself approve a source.
- 3x-ui isolated E2E run [48512479075](https://github.com/ZelleoO/RouteWeaver/actions/runs/48512479075) completed SUCCESS on the same code HEAD: pinned 3x-ui 3.12.0, Xray-core 26.11.9, disposable panel API, guarded apply and active Xray routing assertions all passed.
- No stable tag/Release, merge to main, source activation or production deployment occurred. Real external DIRECT/VPN egress, DNS/DoH, QUIC/HTTP3 and VPN-outage acceptance remain open; native macOS ARM64 execution and real published-Release install/update also remain open.

## Trust downgrade regression acceptance — 2026-12-10

- Follow-up review found that an unsigned configuration could potentially replace a previously verified signed source state. Fixed at three boundaries: signed ingestion rejects unsigned replacement, `keep_previous` rejects signed cached state under unsigned configuration, and `SaveSourceState` independently enforces trust-transition invariants. Runtime also requires `rollback_protection: true` even for programmatic callers that bypass YAML validation.
- Regression tests cover direct signed-to-unsigned rejection before raw snapshot creation, unsigned fallback rejection, runtime rollback-protection enforcement and the state-write transition matrix (mode changes, signature type/key changes, version rollback and same-version content mutation).
- Push CI [48514280318](https://github.com/ZelleoO/RouteWeaver/actions/runs/48514280318) SUCCESS on code HEAD `80fcd3aeb41123655aedcbaf95d35132ce196ea23bfbb0a7cfdb9586303b2be7`: Go tests, vet, build, TUF/SLSA verification, CLI smoke, Xray-core 26.11.9 validation, prepare-xray integration, native archive smoke on Linux amd64/arm64, Windows amd64/arm64 and macOS Intel, Windows tests/CLI and macOS updater lifecycle all passed.
- The separate pinned 3x-ui 3.12.0 + Xray-core 26.11.9 E2E [48514280191](https://github.com/ZelleoO/RouteWeaver/actions/runs/48514280191) was still running when this note was prepared. Do not mark that run complete until its final conclusion is SUCCESS.
- No source activation, stable tag/Release, merge to main or production deployment.
## Follow-up E2E confirmation — 2026-12-10

The pinned 3x-ui isolated E2E [48514280191](https://github.com/ZelleoO/RouteWeaver/actions/runs/48514280191) has now completed SUCCESS on code HEAD `80fcd3aeb41123655aedcbaf95d35132ce196ea23bfbb0a7cfdb9586303b2be7`. Pinned 3x-ui 3.12.0 and Xray-core 26.11.9 build, isolated routing-data bundle, disposable panel identity/TLS/API token, guarded apply and active Xray routing assertions all passed. The earlier note that this run was in progress is superseded.

Documentation-only commits `34e55332` and `d1166176` record the trust downgrade review. The current branch tip may therefore be newer than the exact tested code HEAD; no code changed after `80fcd3a` in those documentation commits. No merge, stable tag/Release, feed activation or production deployment occurred.
## Cached-state trust consistency and final CI — 2026-12-10

- `sources.ValidateSourceStateTrust` is now enforced in source ingestion, `keep_previous` fallback and CLI `runBuild`. This closes the no-fetch path where `build` could use cached data without checking that the cached signature type and key still match current configuration. Signed config requires matching signed state/key and `rollback_protection: true`; unsigned config cannot reuse signed state.
- Push Go Test [48515439706](https://github.com/ZelleoO/RouteWeaver/actions/runs/48515439706) SUCCESS on code HEAD `3c3bfa5c6e46f2a02fe5c61fe799456f7a0d4bce75f03ce83018ca534f8fa059`.
- PR Go Test [48515450132](https://github.com/ZelleoO/RouteWeaver/actions/runs/48515450132) SUCCESS on the same code HEAD.
- PR pinned 3x-ui 3.12.0 + Xray-core 26.11.9 E2E [48515449440](https://github.com/ZelleoO/RouteWeaver/actions/runs/48515449440) SUCCESS; push E2E [48515440132](https://github.com/ZelleoO/RouteWeaver/actions/runs/48515440132) SUCCESS. Disposable panel API/TLS, guarded apply and active Xray routing assertions passed.
- Native archive smoke and updater lifecycle matrix passed on Linux amd64/arm64, Windows amd64/arm64 and macOS Intel amd64; Windows tests/CLI, macOS updater lifecycle, Go vet, TUF/SLSA, Xray-core validation, prepare-xray integration and external read-only source audit passed. Native Apple Silicon macOS execution remains unverified due runner availability.
- Latest source-code commit in this test set: `3c3bfa5c6e46f2a02fe5c61fe799456f7a0d4bce75f03ce83018ca534f8fa059`. Subsequent documentation-only commit(s) do not alter code. PR #1 remains open/unmerged; no stable Release/tag, source activation or production deployment.

## Provider-neutral signature verifier abstraction — 2026-12-10

- Added SourceSignatureVerifier with provider-specific Verify, ValidateMetadata and ValidatePayload operations. Snyfer is the first and only registered implementation; unknown signature types fail closed.
- Source ingestion dispatches through the verifier registry. Persisted snapshot/state evidence validation is delegated to the verifier, while shared trust-transition rules remain provider-independent.
- Added regression coverage for known verifier dispatch, canonical payload output, evidence validation and unknown-type rejection. Updated docs/fetcher-and-snapshots.md.
- Code tested by pending PR workflows at checkpoint: Go tests [48520464252](https://github.com/ZelleoO/RouteWeaver/actions/runs/48520464252), 3x-ui isolated E2E [48520464413](https://github.com/ZelleoO/RouteWeaver/actions/runs/48520464413). External read-only feed audit [48520464257](https://github.com/ZelleoO/RouteWeaver/actions/runs/48520464257) completed SUCCESS. Do not treat the Go test or 3x-ui E2E as passed until their final conclusions are SUCCESS.
- Code commit: 19ea80affd0ae030aca13cce2ac098508e7f455335a8057b30b622d84975f6c9. Documentation commit: 47476340d3aab8d218c2af4eb80aca59749ed0cc9a1328de9eb4081f5fd9bb06. No new provider activated, no licensing status changed, no merge/stable Release/production apply.


### Verifier import correction and rerun — 2026-12-10

The first verifier-refactor E2E attempt exposed a compile-time import regression in internal/sources/state.go (missing encoding/hex and unused strings). Corrected in 0115f9cb5fed6795e4480c6c80929f1e396d3cc0efb34b03c51805b2afcbbfac. On the corrected commit, push Go job Test completed successfully, including go test ./..., TUF/SLSA verification, go vet, build, CLI smoke, pinned Xray-core 26.11.9 validation and prepare-xray integration. The full Go workflow remains in progress for cross-platform packaging and native tests (run 48521282376); PR Go workflow 48521293052 is also in progress. Push 3x-ui E2E 48521282327 and PR E2E 48521293041 remain in progress during pinned 3x-ui build. External read-only audit 48521293040 completed SUCCESS. Do not mark the full acceptance gate green until all workflow conclusions are SUCCESS.


## Signed LKG verifier lifecycle and build-path validation — 2026-12-10

Code HEAD `4d94371e8c8d848de3d87b47906193aa2e2874c8846742930e2a930775f7380c` includes the signed-cache integrity and freshness enforcement:

- Reopens the immutable raw envelope and verifies its SHA-256 and Ed25519 signature against the configured pinned key before cached data is consumed.
- Reconciles persisted verification metadata with the signed envelope and normalized parsed payload; checks verification timestamp consistency with the snapshot.
- Enforces `max_age` on cached signed state. A stale LKG forces an update even before `update_interval`; no-network builds reject stale data.
- Tampered cached snapshots fail closed. Lower signed versions and same-version content mutation are rejected before snapshot publication. Quality-rejected candidates may retain a diagnostic raw snapshot but do not replace the previous LKG.
- Signed/unsigned trust transitions remain rejected; local-admin rollback of the complete state/snapshot directory remains outside the protection boundary.

Validation:
- Push Go tests [48526635115](https://github.com/ZelleoO/RouteWeaver/actions/runs/48526635115): SUCCESS, including go test ./..., TUF/SLSA, vet/build/CLI, Xray-core 26.11.9 validation, prepare-xray integration, Windows tests, macOS updater lifecycle, native archives and read-only feed audit.
- PR 3x-ui 3.12.0 + live Xray routing E2E [48526644660](https://github.com/ZelleoO/RouteWeaver/actions/runs/48526644660): SUCCESS.
- PR external read-only audit [48526644710](https://github.com/ZelleoO/RouteWeaver/actions/runs/48526644710): SUCCESS.
- PR Go tests [48526644591](https://github.com/ZelleoO/RouteWeaver/actions/runs/48526644591) and push 3x-ui E2E [48526635129](https://github.com/ZelleoO/RouteWeaver/actions/runs/48526635129) were pending when this note was prepared. Do not mark the entire push/PR matrix green until both conclude SUCCESS.

No merge, stable Release/tag, production source activation or deployment. Snyfer and Antifilter remain disabled pending quality and licensing approval.


## Windows helper-process negative acceptance — 2026-12-10

The Windows PowerShell lifecycle test now exercises the compiled production update helper as a separate process with deliberately incorrect staged-binary SHA-256 values for both install and rollback. It verifies that failed install leaves the current executable unchanged and does not create a backup; failed rollback leaves both the current executable and known-good backup unchanged and does not create a failed-image copy. Both failure paths require an error result and readiness-marker cleanup. The existing positive path still verifies install of a replacement executable, preservation of the prior binary, production CLI rollback command, and preservation of the failed binary for recovery.

This adds explicit process-level coverage for the helper's fail-closed integrity branches on install and rollback; it does not yet close the Windows updater release gate until the Windows CI job on the latest HEAD completes successfully. The test uses a deterministic local fixture and does not download or install a production release.


## Windows helper lifecycle CI and network-family hardening — 2026-12-10

- On code/test HEAD `f50f12302a51032ffb3f8fe0f8a1d24ea55690c738bc1abe94bf9e4940ecb2a4`, push Go workflow [48534087249](https://github.com/ZelleoO/RouteWeaver/actions/runs/48534087249) completed SUCCESS. The native Windows tests job passed Go tests, vet, build and the Windows CLI smoke script, including the production updater/helper process lifecycle and both invalid-digest install/rollback rejection cases. Native Windows amd64/arm64 archive smoke, Linux amd64/arm64, macOS Intel lifecycle, and read-only feed audit also passed on that push run.
- PR 3x-ui isolated E2E [48534097355](https://github.com/ZelleoO/RouteWeaver/actions/runs/48534097355) completed SUCCESS on the same HEAD. PR Go workflow [48534097323] had its Windows tests job SUCCESS, macOS updater lifecycle SUCCESS, native archives SUCCESS and the Linux Test job still finishing cross-platform packaging at the last observation; do not report the entire PR workflow as green until its final conclusion is SUCCESS.
- Network acceptance review found that probes described as IPv4 could select IPv6 on dual-stack hosts. `scripts/network_acceptance.sh` now explicitly uses `curl --ipv4` for IPv4 HTTPS, DoH and HTTP/3 probes and `dig -4` for DNS UDP/TCP source checks. IPv6 checks remain explicitly `curl --ipv6` and `dig -6`. Fake-tool tests now reject missing or conflicting address-family flags. This improves determinism but does not execute the probes through a RouteWeaver datapath.
- Updater security boundary: production CLI installation verifies the exact release archive SHA-256 and GitHub Sigstore/SLSA provenance before staging the binary. The Windows helper then checks the staged executable SHA-256 against the digest supplied by the parent process; this is an integrity handoff, not an independent provenance verifier. The helper and its adjacent files are not protected against a same-user/local administrator able to modify the installation directory. The rollback backup is a local file, not a separately signed recovery artifact.
- Windows release archives include `routeweaver-update-helper.exe`, but the current self-update extraction replaces only `routeweaver.exe`; an already-installed helper is not automatically refreshed by CLI self-update. Updating helper code therefore still requires replacing the complete release archive manually. No Authenticode signature is currently applied to Windows binaries; GitHub provenance is verified by RouteWeaver updater, not by Windows SmartScreen.
- Real clean-machine installation/update/rollback against an actual RouteWeaver-tagged prerelease with its tag-specific attestation remains untested until a prerelease is explicitly authorized. No tag or Release was created for this test.
- The controlled external DIRECT/VPN datapath is not attached to this CI environment. Real DNS source/leak, IPv6 egress, HTTP/3 QUIC handshake and VPN-outage fail-closed acceptance remain open; the manual script requires real expected egress addresses and a running UDP-capable Xray TUN/transparent datapath.


## Final CI reconciliation for HEAD d2deb6e — 2026-12-10

The previously pending workflows for commit `d2deb6e13f9a7109c316e44e3fd9b26dbb9c569ecc499b8e88d411e8efbb0649` have now completed:

- Push Go [48534875158](https://github.com/ZelleoO/RouteWeaver/actions/runs/48534875158): SUCCESS.
- PR Go [48534881473](https://github.com/ZelleoO/RouteWeaver/actions/runs/48534881473): SUCCESS. The job matrix confirms Go tests, TUF/SLSA verification, Xray-core 26.11.9 validation and prepare-xray integration, Windows tests and CLI smoke, macOS updater lifecycle, and native Linux/Windows/macOS archive smoke all passed.
- PR 3x-ui isolated E2E [48534881219](https://github.com/ZelleoO/RouteWeaver/actions/runs/48534881219): SUCCESS.
- PR external feed read-only audit [48534881257](https://github.com/ZelleoO/RouteWeaver/actions/runs/48534881257): SUCCESS.

This closes the CI execution gate for HEAD d2deb6e only. It does not close real external datapath acceptance, clean-machine published-release installation, source licensing approval, or the Windows helper self-update limitation. The helper is still not refreshed by CLI self-update; a safe second-process replacement design and its Windows success/failure lifecycle tests remain required. No merge, release/tag, production feed activation or deployment was performed.


## Windows Paired Updater — legacy migration rollback acceptance (2026-12-11)

Implemented on integration head `018510f9bee8d5f3918aa971864595d233bd452879e1d939a0b98364d8b5c15d` with code commit `84c32e46823e7111e17d3f30d4c0211d16dda678feeb85d43e40bc4862f3ca41` and process-matrix commit `018510f9bee8d5f3918aa971864595d233bd452879e1d939a0b98364d8b5c15d`.

- Rollback now supports a first paired install whose previous state was CLI-only. The all-zero `helper_new` digest explicitly means the restored helper target must be absent; it is not treated as a file hash.
- The current v2 helper is the rollback worker. It preserves the current helper as a failed snapshot, persists `remove_helper` before deletion, verifies the digest before deleting, and only commits after verifying the CLI-only state.
- Recovery accepts a missing helper only at the journaled `failed_pair_durable:remove_helper` boundary or later verified phases. An unexpected helper digest fails closed and is preserved.
- Added direct journal/transaction tests and a native Windows process-level crash matrix covering seven legacy rollback boundaries, including interruption after helper deletion but before phase advancement.

CI [48726561812](https://github.com/ZelleoO/RouteWeaver/actions/runs/48726561812) completed SUCCESS:
- Linux: dependency verification, full Go tests, vet, and Windows CLI/helper cross-build — PASS.
- Native Windows: dependency verification, full Go tests, vet, updater smoke, six paired-install crash boundaries, six helper-to-helper rollback boundaries, and seven legacy CLI-only rollback boundaries — PASS.
- The Windows log confirms failed CLI/helper snapshots are retained and disposable artifacts are cleaned, including the deferred-delete fallback for the running helper self-copy.

This closes the CI/process-matrix gate for the tested integration snapshot. It does not replace a real clean-machine Windows install/update/rollback test against a published RouteWeaver prerelease and tag-specific provenance. PR #4 remains draft/open/unmerged; `main` is unchanged. No Release/tag, production feed activation, deployment, or public data publication was performed.

## Acceptance audit checkpoint — 2026-12-11

### Windows Paired Updater

- Paired CLI/helper updater v2 is implemented on PR [#4](https://github.com/ZelleoO/RouteWeaver/pull/4), branch `feature/paired-updater-v2-integration`, targeting this release-prep branch.
- Tested pre-hardening heads `018510f9...` and docs head `5f2a39ea...` passed native Windows and Linux CI runs [48726561812](https://github.com/ZelleoO/RouteWeaver/actions/runs/48726561812) and [48727022327](https://github.com/ZelleoO/RouteWeaver/actions/runs/48727022327).
- A code review found the CLI checked only the final install directory for reparse points before writing staging files, while the helper checked the full ancestor chain. The CLI now checks every path component before staging and has Windows tests for ancestor junction/symlink rejection and ordinary nested paths. Validation for code head `6af0c89e...` and documentation head `b2410481...` is running; do not mark this fix accepted until both CI runs complete.
- This is an internal technical review, not an independent maintainer/security review. PR #4 remains Draft/open/unmerged.
- [x] Published Windows amd64 install/update/rollback against immutable prerelease archives RC.2 → RC.4 passed on a clean GitHub-hosted Windows runner with exact SHA-256 and GitHub attestation verification; production paired install, backup retention, production rollback and cleanup passed in runs [48745697955](https://github.com/ZelleoO/RouteWeaver/actions/runs/48745697955) and [48748527361](https://github.com/ZelleoO/RouteWeaver/actions/runs/48748527361). [ ] User-hardware Windows 10/11 acceptance, independent security review and published-archive lifecycle on other OS/architectures remain open.

### Source and category audit

- No production source registry exists. All third-party feeds remain disabled.
- Snyfer's CC BY 4.0 feed-data grant and signed envelope are verified, but the candidate is currently mapped to `blocked-domains` (VPN action). Its threat/risk semantics require a BLOCK action. Do not activate until the project owner approves the category mapping and the validator/tests are aligned.
- Antifilter's live feed parser passes bounded malformed-entry checks, but 8 single-label and 7 PSL-boundary indicators keep it REVIEW REQUIRED and disabled.
- Other source rights/provenance remain insufficient or incompatible as detailed in `docs/source-audit.md`.

### Routing-data Release lifecycle

- Synthetic publisher → downloader → repeat update → corrupt update/LKG recovery passed in PR #1 CI [48541084888](https://github.com/ZelleoO/RouteWeaver/actions/runs/48541084888). Publisher behavior uses a fake GitHub CLI; builder/downloader use production code and deterministic fixtures.
- This is reproducible synthetic lifecycle evidence, not a real GitHub routing-data Release built from approved production feeds.
- Production lifecycle remains blocked until feed rights and source-category decisions are resolved.

### Xray, DNS, IPv6 and QUIC

- Xray-core 26.11.9 local runtime harness passed BLOCK/PRIVATE/Force VPN/Force Direct/geoblock/default routing, IPv4/IPv6 rules, UDP/443 outbound selection, DNS UDP/TCP/DoH and TLS SNI/HTTP Host sniffing in CI run [48541084888](https://github.com/ZelleoO/RouteWeaver/actions/runs/48541084888).
- These are local fixtures and outbound-selection assertions. They do not prove external VPN egress, DNS-leak absence, IPv6 egress through a real tunnel, or a successful QUIC/HTTP3 handshake.
- `scripts/network_acceptance.sh` and fixture tests are present. The script has not been run against controlled real DIRECT/VPN endpoints; this remains an external acceptance gate.

### Xray deployment and 3x-ui

- Linux/systemd guarded activation with backup, health checks, traffic probes and recovery is implemented, but has not been accepted on a production server.
- Disposable real-panel E2E [48541084894](https://github.com/ZelleoO/RouteWeaver/actions/runs/48541084894) passed against pinned 3x-ui 3.12.0 + Xray-core 26.11.9: API write/read-back, Xray hot-apply, 13 route assertions and negative rollback restoration.
- The panel/Xray fixture uses synthetic outbounds; `routeTest` verifies outbound selection, not real internet egress or live VPN tunnel delivery. The version/OS matrix and production API concurrency constraints remain open. Keep 3x-ui apply experimental.

### Release decision

Stable v1.0.0 remains **NOT READY**. No tag, CLI Release, production routing-data Release, source activation, PR merge or deployment was performed. The open gates above must be closed with evidence, not inferred from green fixture CI.
## Published Windows updater acceptance — 2026-12-11

- [x] Published Windows amd64 acceptance uses immutable prerelease archives `v1.0.0-rc.2` → `v1.0.0-rc.4`; both exact `SHA256SUMS` entries and GitHub build provenance attestations are verified before installation.
- [x] On a clean GitHub-hosted Windows runner, the production updater installed the exact CLI/Helper pair, retained both previous-version backups, ran `rollback-self-update`, restored the exact previous pair and consumed both backups.
- [x] Repeat branch-push run [48748527361](https://github.com/ZelleoO/RouteWeaver/actions/runs/48748527361) passed Linux and Windows full Go tests, `go vet`, Windows updater smoke, paired install/rollback crash matrix, legacy CLI-only rollback crash matrix and the real published RC.2 → RC.4 acceptance.
- [x] Transaction journal enforces the CLI-only `remove_helper` intent and rejects mismatched helper restore/removal operations. A durable rollback manifest now binds previous CLI/Helper backups and the installed pair by SHA-256; missing or corrupted backups fail closed. The staged v2 helper can create the manifest from an older CLI's validated `prepared` protocol-v2 journal. Full Linux/native Windows tests, vet, updater smoke, paired/legacy crash matrix and published RC.2 → RC.4 Windows acceptance passed on code head `18f6a3cc...` in [run 48756440228](https://github.com/ZelleoO/RouteWeaver/actions/runs/48756440228).
- [ ] Independent security review, user-hardware Windows 10/11 acceptance, other OS/architectures, licensed production feeds, real routing-data Release lifecycle and external DIRECT/VPN/DNS/QUIC acceptance remain open.

PR #4 remains Draft/open/unmerged and targets `release/v1.0.0-prep`; `main` remains unchanged. Stable `v1.0.0` is NOT READY.


## Latest updater security and acceptance checkpoint — 2026-12-11

- [x] Published Windows amd64 RC.2 → RC.4 install and rollback passed with exact SHA256SUMS and GitHub attestation verification. CI run [48763934291](https://github.com/ZelleoO/RouteWeaver/actions/runs/48763934291) passed Linux and native Windows suites, vet, updater smoke, paired/legacy crash matrix and the real published-archive acceptance.
- [x] Pinned 3x-ui 3.12.0 + Xray-core 26.11.9 live routing E2E passed on the same head in [run 48763942161](https://github.com/ZelleoO/RouteWeaver/actions/runs/48763942161).
- [x] Follow-up Windows acceptance polling was changed to hash CLI/Helper through handles opened with `FileShare.ReadWrite | FileShare.Delete`, without launching the CLI during replacement. This removed a test-induced image-lock race.
- [x] Rollback and recovery now validate the full installation-directory ancestor chain before reading journals, manifests, backups or helper files. Helper itself validates the journal parent before opening the journal.
- [x] Committed cleanup retains `HelperWorkerStage` until the committed journal has been removed. If journal deletion is denied, the verified recovery executable remains available; if the process stops after journal removal, any remaining worker is only an orphaned temporary file.
- Current code head: `86a7b5a8a7373aecfb4f44d6ff7657aa0e7ff5a5303085f75b7ae3659a99ba5f`. Linux tests, vet and Windows cross-build passed on this head; native Windows suite and current 3x-ui E2E are still running.
- PR #4 remains Draft/open/unmerged and targets `release/v1.0.0-prep`; `main` and published tags are unchanged.
- Remaining blockers: independent security review; user-hardware Windows 10/11; clean install and update/rollback on Linux/macOS and Windows arm64; licensed production feeds and real routing-data Release lifecycle; external DIRECT/VPN egress, DNS leak, QUIC/HTTP3 and outage acceptance; wider deployment matrix. Stable v1.0.0 remains NOT READY.

## Post-lock installation-path revalidation — 2026-12-11

The Windows helper now revalidates the complete installation directory chain after acquiring the exclusive transaction lock and before rereading the journal or touching transaction files. This closes a path-swap window in which an ancestor could be replaced by a reparse point between the initial directory validation and lock acquisition. The check is performed while holding the lock; it does not claim protection against a same-user/local-administrator attacker who can continuously mutate the installation directory. Commit `855fc0071da8ec2a9586ce295428f6d49ef5cb8e6dbe1fe0384d102aacadaf93` contains this hardening; CI is pending.


## Release workflow input hardening — 2026-12-11

- Internal audit found direct interpolation of the user-controlled release tag (`github.ref_name`) into shell and PowerShell source in the tag-triggered release workflow.
- Fixed in commit `c265ed8`: the tag is validated against the strict semantic-version pattern before tagged-source download; shell and PowerShell consume the tag through the `VERSION` environment variable rather than inline source interpolation. The Windows clean-machine acceptance source-download step applies the same validation.
- This closes the identified command-substitution vector in the source-download commands. Exact-head Linux/native Windows validation is pending. No new tag, Release, or production action was performed.

## Release workflow repair and verification — 2026-12-11

- Follow-up review caught a malformed duplicate in the Windows published-updater acceptance job introduced while applying the release-tag injection fix. The acceptance job was reconstructed as one complete block in commit `6058551`; no test tag or Release was created.
- Current workflow inspection confirms one Windows acceptance job, strict tag validation before source download, environment-variable tag transport, and no direct `github.ref_name` interpolation in source-download URLs. The branch push after the repair did not reproduce the immediate release-workflow validation failure seen on intermediate commits.
- Preceding head `6f0c12b` passed Linux and native Windows paired-updater validation, including full tests, vet, updater smoke, crash matrix and published RC.2 → RC.4 install/rollback [run 48774871939](https://github.com/ZelleoO/RouteWeaver/actions/runs/48774871939). Native Windows logs confirm ACL tests, symlink ancestor rejection and actual junction rejection all executed and passed.
- Exact-head validation for `6058551` is running [run 48775289422](https://github.com/ZelleoO/RouteWeaver/actions/runs/48775289422): Linux PASS; native Windows full suite in progress.


## Exact-head CI and 3x-ui regression checkpoint — 2026-12-11

Code head at this checkpoint: `2fab2729bbd477d307bc9cd85c11410b7147c6b946689d354bbe7823da49920b`.

- [x] Added `TestApplyRefusesConcurrentPanelEditAfterBackup`: simulates an administrator changing the panel template after backup creation but before the immediate pre-write recheck. The test verifies that RouteWeaver refuses to write, preserves the administrator's newer configuration, makes zero update API calls, and retains the backup.
- [x] Exact-head paired updater validation [run 48776995688](https://github.com/ZelleoO/RouteWeaver/actions/runs/48776995688) completed SUCCESS on Linux and native Windows: actionlint, dependency verification, full Go tests, `go vet`, Windows CLI/Helper cross-build, updater smoke, paired install/rollback crash matrix, and published RC.2 → RC.4 Windows amd64 install/rollback acceptance.
- [x] The new concurrent-panel-edit regression test passed in both Linux and native Windows logs. Windows backup ACL and reparse/junction tests also passed.
- [x] Exact-head isolated real-panel integration [run 48777003069](https://github.com/ZelleoO/RouteWeaver/actions/runs/48777003069) completed SUCCESS against pinned 3x-ui 3.12.0 + Xray-core 26.11.9. It verified real API write/read-back, guarded apply, active route selection for block/VPN/direct domain and IP cases, UDP/443 and IPv6 route-selection cases, and negative-path rollback restoring the original template/runtime/route baseline.
- [ ] These hosted tests do not establish external DIRECT/VPN packet delivery, public egress IP, DNS leak resistance, a real QUIC handshake, system-wide DNS interception, user-hardware compatibility, or support for other panel/Xray versions. Those remain explicit release blockers.

PR #4 remains Draft/open/unmerged and targets `release/v1.0.0-prep`; `main` and published tags remain untouched. Stable `v1.0.0` remains NOT READY.


## GitHub Actions supply-chain pinning — 2026-12-11

- Audited every workflow under `.github/workflows/` on PR #4's feature branch. All external actions previously referenced by mutable version tags were pinned to the exact commit currently referenced by the corresponding upstream version tag; human-readable version comments are retained.
- Pinned `actions/setup-go@v7.1.0` to `d8cbb8045d7f43706b9177cceb36c1f91a6644d5`; `actions/setup-node@v4.4.0` to `49933ea5288caeca8642d1e84afbd3f7d6820020`; `actions/upload-artifact@v4` to `ea165f8d65b6e75b540449e92b4886f43607fa02`; and `actions/download-artifact@v4` to `d3f86a106a0bac45b974a628896c90dbdf5c8093`. Existing `actions/attest-build-provenance` was already SHA-pinned.
- The SHAs were read from the official `actions/*` GitHub repositories' tag refs, not guessed. This makes action selection immutable for these workflow references; it does not replace routine upstream review/update of pinned dependencies.
- Changed workflows: `.github/workflows/antifilter-go-parser-audit.yml`, `paired-updater-integration-ci.yml`, `release.yml`, `test.yml`, `three-x-ui-e2e.yml`, and `update-sources.yml`. `release-smoke.yml` contains no external action references.
- Exact-head CI is pending; do not treat the workflow-only change as validated until the paired-updater and 3x-ui workflows finish successfully.
- PR #4 remains Draft/open/unmerged. No changes to `main`, tags, Releases, or production infrastructure.


- Added `.github/dependabot.yml` with weekly GitHub Actions dependency checks so immutable action pins receive reviewable update PRs rather than silently drifting. Dependabot configuration itself is not a substitute for reviewing upstream release notes and CI.


## GitHub Actions Node.js runtime modernization — 2026-12-11

- Follow-up to the immutable SHA pinning audit found GitHub runner warnings for actions still targeting Node.js 20. The verified pinned actions were advanced to upstream Node.js 24 releases while retaining immutable commit references.
- `actions/setup-node` → v7.2.0, commit `8fccf151e3ba8038c300f83b40c8fd1e94f9c5ce`.
- `actions/upload-artifact` → v7.0.2, commit `cf430e030ddbb5b0abf93d22962f4752f3646cd9`.
- `actions/download-artifact` → v8.0.2, commit `9000827ccba6bdab643e8b6fd33ac0654aef8333`.
- Confirmed upstream `action.yml` for all three declares `runs.using: node24`. Reviewed the inputs used by this repository: artifact `name`, `path`, `if-no-files-found`, `retention-days`, and download `merge-multiple` remain available. Existing setup-go was already Node 24.
- Exact-head CI/E2E validation is pending. No Release or tag was created.


## Exact-head CI checkpoint — 2026-12-11 · HEAD `7d957e115ba5e2e1810372aa64319fe5de1a1a201f158de9bfb9f62f1d9d963f`

- [x] Paired updater integration [run 48780374758](https://github.com/ZelleoO/RouteWeaver/actions/runs/48780374758): Linux and native Windows jobs completed SUCCESS on this exact HEAD. Both passed dependency verification, full Go tests and `go vet`; Linux passed the pinned actionlint v1.7.12 workflow lint and Windows CLI/Helper build. Native Windows updater smoke and the full paired-install, paired-rollback and legacy CLI-only rollback crash matrix passed.
- [x] Published Windows amd64 acceptance in the same Windows job: existing RC.2 and RC.4 archives passed SHA-256 manifest and GitHub attestation verification; production updater installed the exact RC.4 CLI/Helper pair, retained both backups, then rollback restored the exact RC.2 pair and consumed both backups.
- [x] Pinned 3x-ui 3.12.0 + Xray-core 26.11.9 E2E [run 48780383435](https://github.com/ZelleoO/RouteWeaver/actions/runs/48780383435): disposable real-panel API write/read-back, guarded Apply, Xray hot-apply and 13 live route-selection assertions passed, including UDP/443 and IPv6 cases; negative path restored the original template/runtime/route baseline.
- [x] The actionlint gate ran against every `.github/workflows/*.yml` file and its pinned archive SHA-256 check passed. The paired-updater logs contain no Node.js 20 deprecation warning after the Node 24 action modernization.

**Evidence boundary:** these hosted tests do not prove external DIRECT/VPN packet delivery, public egress identity, DNS leak resistance, a real QUIC/HTTP3 handshake, system-wide DNS interception, or user-hardware/other-OS compatibility. The tag-triggered Release workflow itself was not executed; no new tag or Release was created.

PR #4 remains Draft/open/unmerged and targets `release/v1.0.0-prep`. `main`, tags, Releases, production feeds and production infrastructure remain untouched. Stable v1.0.0 remains **NOT READY**.
