# Проверка происхождения CLI при self-update

Статус: реализовано в рабочей ветке `release/v1.0.0-prep`; обязательная проверка включена в production self-update. Полная проверка RouteWeaver-tagged prerelease остаётся release acceptance gate до появления разрешённого prerelease.

## Текущее состояние публикации

`.github/workflows/release.yml` уже:
1. собирает шесть platform archives;
2. создаёт `SHA256SUMS`;
3. выпускает GitHub build provenance attestation для всех файлов в `dist/*`, включая архивы и `SHA256SUMS`;
4. проверяет каждую attestation через `gh attestation verify`;
5. только после этого публикует GitHub Release.

Следовательно, updater не должен создавать собственный формат подписи или менять release workflow ради повторного выпуска provenance. Его задача — независимо проверить уже публикуемую GitHub attestation без обязательной установки GitHub CLI.

## Обязательный алгоритм

Для каждого обновления:

1. Получить metadata ожидаемого GitHub Release и выбрать ровно один asset для текущих GOOS/GOARCH.
2. Скачать архив в ограниченный временный файл; проверить объявленный размер и вычислить SHA-256 по фактическим байтам.
3. Скачать `SHA256SUMS` из того же Release и проверить точную запись для выбранного имени asset. Дубликат или отсутствие записи — ошибка.
4. Запросить публичный GitHub REST endpoint `GET /repos/{owner}/{repo}/attestations/sha256:{digest}?predicate_type=provenance`. Отсутствие attestation — ошибка, а не повод перейти на checksum-only режим.
5. Проверить, что ответ относится к ожидаемому репозиторию и содержит ограниченное число candidate attestations. Не доверять полям API как доказательству подписи.
6. Получить Sigstore bundle по `bundle_url` с отдельными ограничениями безопасности (ниже).
7. Проверить bundle через GitHub-specific trusted root, загружаемый/обновляемый через TUF mirror `https://tuf-repo.github.com`. Для pinned GitHub Actions bundle требовать RFC 3161 signed timestamp (`WithSignedTimestamps(1)`) и проверку Fulcio certificate. Не требовать Rekor inclusion/SCT, если используемый GitHub trust domain не включает их в bundle; это отличается от Sigstore public-good trust domain.
8. В policy одновременно зафиксировать:
   - алгоритм и digest именно скачанного архива;
   - OIDC issuer `https://token.actions.githubusercontent.com`;
   - точную identity workflow `https://github.com/ZelleoO/RouteWeaver/.github/workflows/release.yml@refs/tags/{tag}`.
9. После криптографической проверки проверить содержимое in-toto/SLSA provenance: ожидаемый repository URI, tag/ref, source commit и builder/workflow должны соответствовать запрошенному Release. Не принимать только совпадение digest при произвольной identity.
10. Только после всех проверок разрешить штатную установку через существующий staging/helper/backup lifecycle. Любая ошибка сохраняет текущий бинарный файл и LKG.

Верификация должна применяться к архиву, а не только к checksum manifest. Attestation на `SHA256SUMS` полезна как дополнительное доказательство, но не заменяет проверку архива.

## Безопасность получения bundle

`bundle_url` приходит из GitHub API и является недоверенным сетевым вводом, даже если API ответ подписан TLS.

- Разрешать только HTTPS, порт 443, без userinfo, fragment и IP-literal hostname.
- Ограничить hostname доменом Azure Blob Storage, используемым GitHub artifact attestations: hostname должен оканчиваться на `.blob.core.windows.net` и иметь непустой tenant label. Не принимать произвольные домены или похожие суффиксы.
- Запретить redirects; не пересылать GitHub Authorization header на blob host.
- Отключить proxy environment overrides для этого запроса, если они обходят модель проверки адреса.
- Разрешать DNS и отклонять loopback, private, link-local, multicast, unspecified и прочие non-public адреса. Подключаться к проверенному IP с сохранением TLS SNI/hostname verification, чтобы избежать повторного DNS lookup между проверкой и соединением.
- Установить короткий timeout, ограничение ответа (например, 8 MiB), ограничение количества attestations и строгую JSON/schema validation.
- Не логировать полный signed URL: query содержит временный bearer SAS token.

GitHub API-запрос и blob-загрузка должны иметь раздельные HTTP clients и разные правила доверия.

## API и библиотека проверки

GitHub REST API поддерживает поиск attestations по subject SHA-256 digest и фильтр `predicate_type=provenance`. Публичные ресурсы доступны без авторизации. Сам GitHub отдельно предупреждает, что для meaningful security signature, timestamps и signer identity должны быть проверены криптографически.

Рассмотренная библиотека `github.com/sigstore/sigstore-go` предоставляет Sigstore bundle verification, TUF trusted root и policy по artifact digest и certificate identity. Версия `v1.4.0` в её `go.mod` требует `go 1.27.0`. В RouteWeaver сейчас `go.mod` требует Go 1.23, а release workflow также использует Go 1.23.x; общий CI уже проверяет Go 1.27.4.

Поэтому добавление `sigstore-go v1.4.0` требует явного согласованного изменения минимальной версии Go, release builder, contributor documentation и CI matrix. Нельзя добавить зависимость, требующую Go 1.27, сохранив release builder на Go 1.23.

Более старые исследованные версии `sigstore-go` требуют Go 1.25.0/1.25.8 или 1.23.0, но не должны выбираться только ради сохранения старого toolchain: сначала необходимо оценить пропущенные исправления и совместимость форматов. Не использовать самописную криптографию как обход зависимости.

## Обязательные тесты до включения

- валидный bundle от ожидаемого workflow и digest;
- другой digest, другой репозиторий, другой workflow path, другой tag/ref и другой OIDC issuer;
- неверная подпись, отсутствующий/невалидный RFC 3161 timestamp, недоверенный Fulcio certificate или ошибка обновления GitHub TUF root;
- неверный/неподдерживаемый predicate type и несовпадение source commit;
- отсутствие attestation, пустой ответ, несколько candidate attestations и malformed API JSON;
- `bundle_url` с HTTP, нестандартным портом, userinfo, IP literal, hostname spoof, redirect, DNS private/loopback/link-local, DNS rebinding, oversized response и timeout;
- TUF root bootstrap/update failure и повреждённый cache;
- Linux, Windows и macOS, включая Windows helper install/rollback lifecycle;
- regression: любая ошибка provenance не меняет установленный executable, backup или LKG.

Тестовые bundles должны быть подписаны тестовой Sigstore identity/trust root и не должны ослаблять production policy.

## Решение на текущем этапе

Не включать provenance verification как обязательный режим до реализации полного алгоритма и кроссплатформенных тестов. Текущая проверка SHA-256 остаётся защитой от случайного повреждения, но не подтверждает издателя. Не использовать checksum-only fallback, не публиковать Release ради теста и не менять `main`.

Источники:
- GitHub REST API: https://docs.github.com/en/rest/repos/attestations
- Sigstore Go verification: https://github.com/sigstore/sigstore-go/blob/v1.4.0/docs/verification.md
- Sigstore Go v1.4.0 module requirements: https://github.com/sigstore/sigstore-go/blob/v1.4.0/go.mod


## Implementation research addendum — GitHub bundle transport

A review of the GitHub CLI implementation revealed an important transport detail missing from the initial design: repository-attestation API responses may contain either an inline Sigstore `bundle` or a signed `bundle_url`. When `bundle_url` is used, the object is Snappy-compressed (GitHub CLI uses `github.com/klauspost/compress/snappy`) and must be decompressed before protobuf JSON parsing. The suffix `.json.sn` in the documented Azure Blob URL reflects this transport. Do not feed compressed bytes directly to `bundle.UnmarshalJSON`.

Implementation requirements refined:

- Prefer a valid inline `bundle` when present; if absent, fetch `bundle_url`. If both are present, verify both or reject inconsistent/multiple representations rather than silently trusting one. The GitHub CLI currently prefers the URL when present, but RouteWeaver should keep one explicit, tested rule.
- For a fetched bundle, enforce a compressed-byte limit and a separate decompressed-byte limit before Snappy decode / protobuf JSON parsing. Do not trust content-length alone.
- Validate the response schema and candidate count; filter by exact `predicateType=https://slsa.dev/provenance/v1` after parsing the signed DSSE payload, not solely by API query parameters.
- The documented sample URL host `tmastaging.blob.core.windows.net` is a staging example; production URL host must be verified from live public API data before finalizing the hostname allowlist. Keep the suffix allowlist narrow to Azure Blob hostnames and never accept `example.com` merely because the REST docs use it as a placeholder.
- GitHub CLI's transport uses Snappy decoding and parses the decompressed bytes as Sigstore protobuf JSON; its API client also follows pagination and can return inline bundles. RouteWeaver should bound pagination/candidate count and not blindly trust the CLI's broader fetch behavior.

The exact workflow predicate expected from GitHub Actions build provenance is SLSA v1: `https://slsa.dev/provenance/v1`. Its workflow metadata is in `predicate.buildDefinition.externalParameters.workflow`, including `repository`, `ref`, and `path`; `resolvedDependencies` records source repository and commit. Require exact repository URL, tag ref, release workflow path and expected source commit in the verified predicate. Confirm `runDetails.builder.id` against the official GitHub Actions workflow build type documentation/sample rather than guessing a builder string.

Reference implementations reviewed:
- GitHub CLI API model and filtering: https://github.com/cli/cli/blob/43d670fd5b2717acf0f6c4069fc15ae9da4e46f9/pkg/cmd/attestation/api/attestation.go
- GitHub CLI fetch/decompress flow: https://github.com/cli/cli/blob/43d670fd5b2717acf0f6c4069fc15ae9da4e46f9/pkg/cmd/attestation/api/client.go
- GitHub repository attestation API: https://docs.github.com/en/rest/repos/attestations
- GitHub Actions SLSA provenance format: https://github.com/actions/attest-build-provenance

This addendum is research only; updater code remains unchanged and mandatory provenance verification remains disabled until full tests pass.


## Pinned GitHub Actions provenance contract — confirmed against the release action

The current release workflow pins `actions/attest-build-provenance` to commit `977bb373ede98d70efdf65b84cb5f73e068dcc2a` (action v2.0.0). Its composite action invokes the predicate generator at `864457a58d4733d7f1574bd8821fa24e02cf7538` and `actions/attest@v3.0.0`; the action package depends on `@actions/attest ^1.6.0`.

For that pinned action version, the actual SLSA v1 contract is:

- Predicate type: `https://slsa.dev/provenance/v1`.
- Build type: `https://slsa-framework.github.io/github-actions-buildtypes/workflow/v1`.
- Builder ID: `https://github.com/actions/runner/github-hosted`.
- `buildDefinition.externalParameters.workflow`: repository URL, tag ref, and `.github/workflows/release.yml` path.
- `buildDefinition.internalParameters.github`: event name, repository ID and owner ID. The pinned action's predicate does not include `runner_environment` here; that value is checked in the verified Fulcio certificate extension instead.
- `buildDefinition.resolvedDependencies`: exactly one source repository URI `git+https://github.com/{owner}/{repo}@refs/tags/{tag}` with the resolved Git commit.
- `runDetails.metadata.invocationId`: the GitHub Actions run and attempt URL.
- The builder ID is the hosted runner identity, not the workflow URI. The exact workflow identity is enforced through the certificate SAN and Fulcio BuildSigner/BuildConfig extensions.

The action supports a glob subject path and can produce one bundle containing multiple subjects. The verifier therefore requires exactly one subject matching the selected archive's basename and SHA-256 digest; it does not incorrectly require the whole bundle to contain only one subject.

## Updater implementation checkpoint — 2026-12-10

Implemented on `release/v1.0.0-prep` (not yet a stable release):

- Added native Sigstore verification using `sigstore-go v1.4.0`, GitHub-specific TUF root from `https://tuf-repo.github.com`, exact certificate identity policy and RFC 3161 signed timestamp verification (`WithSignedTimestamps(1)`). GitHub's pinned attestation bundle uses the GitHub trust domain and does not require public-good Rekor inclusion or CT SCT verification; the verifier mirrors GitHub CLI's verifier policy.
- The downloaded archive is hashed locally; the updater queries the GitHub attestation API for that exact SHA-256, resolves the release tag to its current commit, and verifies repository identity, tag/ref, source commit, release workflow path, builder, event and certificate extensions.
- The API transport accepts bounded inline bundles or Snappy-compressed `bundle_url` payloads. Bundle URL retrieval is HTTPS-only, Azure Blob-host restricted, redirect-disabled, proxy-disabled, DNS-resolved and pinned to public IPs, with compressed/decompressed size limits. Signed query strings are never logged.
- Production `Install` now fails closed if provenance is missing or any claim does not match; the executable and backup are not touched. `InstallWithVerifier` is a deterministic test seam only.
- Minimum build toolchain raised to Go 1.27.0; CI and release builder use Go 1.27.4. This is required by Sigstore Go v1.4.0 and is intentional, not an accidental toolchain drift.
- Added tests for URL/SSRF controls, Snappy bundle transport, SLSA claim mismatch rejection, multi-subject bundles, fail-closed install behavior, and cryptographic verification of upstream Sigstore/GitHub v0.3 bundles.

The GitHub CLI SLSA v1 fixture test runs as a dedicated `integration` CI test: it fetches the current GitHub trusted root through the embedded bootstrap root and live TUF mirror, then verifies a real signed GitHub bundle v0.3 and its RFC 3161 timestamp. A separate older Sigstore fixture tests the public-good trust root. The GitHub fixture is not a RouteWeaver release. The current branch has no public RouteWeaver CLI Release, so the complete self-update flow against a RouteWeaver-produced tag-specific attestation remains an acceptance gate until a future explicitly authorized release candidate exists. Do not create a tag or Release just to test it.


### Trust-domain correction from real GitHub bundle inspection

The first design draft assumed the Sigstore public-good trust domain (Fulcio + CT SCT + Rekor). That assumption was incorrect for the pinned GitHub Actions attestation action. Inspection of the actual GitHub CLI v0.3/SLSA v1 fixture and GitHub CLI verifier showed that GitHub uses its own TUF repository (`https://tuf-repo.github.com`), its own trusted root and RFC 3161 signed timestamps. The production verifier now uses that GitHub trust domain and `verify.WithSignedTimestamps(1)`; it does not require a Rekor entry that the GitHub bundle does not contain. The public-good fixture remains only as a separate library compatibility test.


## Verified production implementation — published Windows acceptance

The earlier sections above are the historical design/research record. Their assumptions about a single GitHub trust root, `WithSignedTimestamps`, the SLSA build type, and builder identity were superseded by live verification against the repository's published RC assets. Do not use those earlier assumptions as the current implementation contract.

Current production verifier behavior:

- Repository visibility is read from the GitHub repository API and validated. Public repositories use the Sigstore public-good TUF trust root; private/internal repositories use GitHub's dedicated TUF trust root.
- Public-repository bundles require certificate transparency SCT verification, a verified Rekor inclusion, and observer timestamps. Private/internal bundles use GitHub's dedicated RFC 3161 timestamp authority.
- Git object IDs from GitHub are accepted only as valid 40- or 64-character hexadecimal IDs. RouteWeaver's current GitHub repository returns SHA-256 object IDs (64 hex characters).
- The GitHub Actions SLSA v1 build type used by the published release workflow is `https://actions.github.io/buildtypes/workflow/v1`.
- For this release workflow, the SLSA `runDetails.builder.id` is the exact workflow identity URI, `https://github.com/{owner}/{repo}/.github/workflows/release.yml@refs/tags/{tag}`. It is not a generic runner ID.
- The verifier binds the artifact digest, certificate issuer and workflow identity, repository identity, workflow path/ref, source commit, release subject name and SLSA claims before the installed executable can be changed.
- No checksum-only fallback is allowed. A failed verification leaves the installed executable unchanged.

Published Windows acceptance is now executed in the ordinary paired-updater integration CI against immutable existing fixtures `v1.0.0-rc.2` -> `v1.0.0-rc.4`. It verifies both published archives' SHA-256 manifests and GitHub attestations, then exercises the production updater harness on a clean Windows runner and verifies exact CLI/Helper install and paired rollback. This runs on normal branch pushes and does not create tags or releases.

Successful evidence:
- CI run 48745697955: https://github.com/ZelleoO/RouteWeaver/actions/runs/48745697955
- Both Linux and Windows integration jobs passed.
- Windows full Go tests, updater smoke, paired install/rollback crash matrix, published archive checksum/provenance checks, real RC.2 -> RC.4 installation and exact paired rollback all passed.
- Published acceptance output included:
  - `PASS: published prerelease installed with the exact provenance-verified CLI/Helper pair and retained both backups`
  - `PASS: published CLI rollback restored the exact previous CLI/Helper pair and consumed both backups`

The release-tag workflow retains its one-time post-publish acceptance job for each future prerelease tag. Ordinary development and repeated acceptance no longer require a new RC tag. Do not create a new RC solely to rerun the published updater test.

Remaining limits: this acceptance proves the published Windows amd64 updater lifecycle for the tested release pair. It does not replace independent security review, other Windows architectures, macOS/Linux self-update acceptance, or the separate real-network routing, licensed-feed and production Xray/3x-ui gates.
