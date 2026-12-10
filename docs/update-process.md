# Автоматическое обновление и гибридная публикация

## Включение автоматизации

Создайте в репозитории рабочие файлы:
- `config/sources.yaml` — реестр включённых источников с проверенными лицензиями;
- при необходимости `config/policy.yaml` — рабочая политика и outbound tags.

Если `config/sources.yaml` отсутствует, scheduled workflow безопасно пропускает обновление. Пример `config/sources.example.yaml` намеренно содержит выключенный источник.

## Триггеры

Workflow `.github/workflows/update-sources.yml` запускается:
- ежедневно в 03:17 UTC;
- вручную через GitHub Actions → Update routing data → Run workflow;
- после изменений `config/sources.yaml`, `config/policy.yaml` или `config/overrides/`.

## Успешное обновление

1. Для каждого включённого источника проверить `update_interval`: если срок с момента последнего успешного состояния ещё не истёк, использовать сохранённое состояние без повторного запроса; иначе загрузить источник через SSRF-защищённый HTTPS Fetcher. При отсутствии предыдущего состояния источник загружается сразу.
2. Сохранить исходный снимок и проверить весь список: каждая запись должна пройти парсинг и нормализацию.
3. Применить `min_entries` и `max_change_percent`; сравнение выполняется с предыдущим last-known-good state. При превышении порога новый state не сохраняется.
4. Для `keep_previous` использовать прошлую успешную версию при ошибке; для `fail` остановить цикл.
5. Добавить локальные ручные списки.
6. Проверить конфликты.
7. Сгенерировать агрегат, Xray routing JSON и GeoSite/GeoIP.
8. Выполнить Go tests, vet и build.
9. Опубликовать GitHub Release с aggregation, Xray routing JSON, manifest, SHA256SUMS и отчётом конфликтов; `geosite.dat` и `geoip.dat` прикладываются независимо, только если они созданы и требуются селекторами маршрутизации.

Генератор проверяет записанный content-addressed bundle (полный набор файлов, SHA256SUMS, manifest и bundle hash) до атомарного переключения `build/latest.json`; повреждённый или содержащий посторонние файлы каталог не становится текущим. Перед публикацией workflow дополнительно запускает `routeweaver verify .` для локального bundle; Release создаётся только если bundle прошёл проверку целостности. Последний успешный routing-data Release не заменяется, пока новый цикл не завершился успешно. Data Releases сначала создаются как draft: все assets загружаются до публикации. Затем workflow одной операцией публикует Release с `make_latest=false` и повторно проверяет оба поля через API. Это исключает окно, в котором незавершённый routing-data Release мог бы временно стать GitHub latest release, предназначенный для CLI `vX.Y.Z`. Логика вынесена в `scripts/publish_routing_data_release.sh`: helper проверяет content-addressed путь, отсутствие symlink, наличие и непустоту обязательных assets, затем выполняет draft → upload → publish → API verification. Поведенческие тесты `scripts/test_publish_routing_data_release.py` используют изолированный fake `gh` и проверяют успешный сценарий, отсутствие обязательного asset, ошибку PATCH, неверное итоговое состояние и выход за пределы `build/releases/`; они запускаются в Go CI. Дополнительный Linux-only Go integration test `TestPublisherOutputCanBeDownloadedAndVerifiedEndToEnd` запускает настоящий shell publisher с fake GitHub CLI, затем строит ответ GitHub Releases из фактически загруженных им assets и передаёт их Go downloader. Он проверяет полный синтетический цикл build → draft upload → publish/API verification → download → SHA/manifest/bundle verification → локальный latest pointer; публичный Release не создаётся и сеть не используется.

## Получение данных конечным пользователем

После успешной публикации routing-data Release пользователь запускает `routeweaver download-data [owner/repo] [data-root]`. По умолчанию используется `ZelleoO/RouteWeaver`. Команда постранично читает список GitHub Releases (до 100 записей на страницу), выбирает самый новый опубликованный тег `routing-data-<run-id>-<attempt>` (старые числовые теги `routing-data-N` также поддерживаются), не путая его с CLI Release `vX.Y.Z`, скачивает фиксированный комплект, проверяет SHA256SUMS, manifest и content-addressed hash, а затем атомарно переключает локальный `build/latest.json`. При ошибке скачивания или проверки предыдущая локальная сборка сохраняется. `routeweaver verify [data-root]` можно запускать отдельно для повторной проверки.

Команда не изменяет live Xray и не перезапускает 3x-ui. Развёртывание остаётся отдельным staging/apply процессом.

## Конфликты внешних источников

Если разные внешние источники противоречат друг другу:
- новая публикация блокируется;
- последний успешный Release остаётся доступен;
- workflow создаёт Pull Request с JSON-отчётом конфликтов;
- администратор проверяет источник или добавляет локальное правило в `config/overrides/`;
- после изменения конфигурации workflow запускается повторно.

Локальные ручные правила не блокируют публикацию: их пересечения разрешаются утверждённой последовательностью приоритетов и отражаются как resolved conflicts.

## Что не публикуется

Workflow не добавляет в Git:
- исходные снимки источников;
- last-known-good state;
- приватные конфигурации;
- UUID, ключи, пароли и токены.

В Release публикуются только агрегированные артефакты и manifest. Содержимое внешних источников разрешено публиковать только при явном `redistribution_allowed: true` и соблюдении атрибуции.
