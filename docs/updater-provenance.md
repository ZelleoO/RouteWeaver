# Проверка происхождения CLI при self-update

Статус: проектирование; автоматическая проверка provenance в self-updater ещё не реализована.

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
7. Проверить bundle через Sigstore trusted root, загружаемый/обновляемый через TUF. Требовать проверку подписи, Fulcio certificate, SCT, transparency-log inclusion и observer timestamps.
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
- неверная подпись, отсутствующий/невалидный SCT, transparency proof или observer timestamp;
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
