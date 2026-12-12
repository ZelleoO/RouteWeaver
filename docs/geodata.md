# GeoSite и GeoIP

RouteWeaver генерирует бинарные `geosite.dat` и `geoip.dat` в protobuf wire format, соответствующем `common/geodata/geodat.proto` закреплённого Xray-core v26.11.9.

## Содержимое

Каждая непустая техническая категория записывается отдельной записью GeoSite или GeoIP. Код категории детерминирован и имеет префикс `ROUTEWEAVER_`:

| Категория RouteWeaver | GeoSite code | GeoIP code |
|---|---|---|
| `blocked` | `ROUTEWEAVER_BLOCKED` | `ROUTEWEAVER_BLOCKED` |
| `private` | — | `ROUTEWEAVER_PRIVATE` (built-in special-use ranges + configured private networks) |
| `force-vpn` | `ROUTEWEAVER_FORCE_VPN` | `ROUTEWEAVER_FORCE_VPN` |
| `force-direct` | `ROUTEWEAVER_FORCE_DIRECT` | `ROUTEWEAVER_FORCE_DIRECT` |
| `blocked-domains` | `ROUTEWEAVER_BLOCKED_DOMAINS` | — |
| `blocked-ipv4` | — | `ROUTEWEAVER_BLOCKED_IPV4` |
| `blocked-ipv6` | — | `ROUTEWEAVER_BLOCKED_IPV6` |

Домены сериализуются с типом protobuf `Domain` (Xray enum value 2). CIDR записывается как бинарный IP-адрес и длина префикса. Пустые категории не создают пустых записей.

## Файлы релиза

`geosite.dat` и `geoip.dat` находятся рядом с `aggregation.json`, `manifest.json` и `xray-routing.json`. Их SHA-256 указывается в manifest и `SHA256SUMS`; содержимое обоих файлов входит в идентификатор bundle, поэтому изменение только GeoData создаёт новую версию артефактов.

## Интеграция и проверка

CI генерирует тестовые assets с content-derived aliases и запускает закреплённый Xray-core v26.11.9 с `XRAY_LOCATION_ASSET`, проверяя загрузку пользовательских `ext:` GeoSite/GeoIP selectors. Это runtime smoke test формата и загрузки файлов.

Production routing JSON использует Xray external selectors `ext:geosite_routeweaver_<hash>.dat:ROUTEWEAVER_*` и `ext:geoip_routeweaver_<hash>.dat:ROUTEWEAVER_*`. `<hash>` — 16 hex-символов, полученных из SHA-256 соответствующего бинарного файла. Это позволяет нескольким версиям RouteWeaver GeoData сосуществовать и не конфликтовать со встроенными базами. Локальные доменные имена остаются inline, чтобы поддерживать dotless hostnames и локальные суффиксы. Bundle сохраняет канонические имена `geosite.dat` и `geoip.dat`, а deployment устанавливает их как отдельные `geosite_routeweaver_<hash>.dat` / `geoip_routeweaver_<hash>.dat`. Штатные `geosite.dat` и `geoip.dat` в каталоге Xray не перезаписываются. Перед применением конфигурации RouteWeaver сверяет digest/alias и требует, чтобы API 3x-ui видел новые файлы и разрешал все используемые категории. Старые версионные файлы пока не удаляются: они нужны для rollback.

`ROUTEWEAVER_PRIVATE` формируется отдельно от агрегированных источников: в него попадают встроенные защищённые special-use диапазоны и пользовательские private networks из policy. Те же эффективные диапазоны добавляются в inline private IP rules.

RouteWeaver не скачивает и не перепаковывает сторонние GeoSite/GeoIP базы автоматически. Сгенерированные assets содержат только данные, прошедшие текущую агрегацию и лицензионную проверку источников.
## Версионная установка в 3x-ui

`apply-3xui --confirm` сначала проверяет bundle и offline Xray config, затем устанавливает custom GeoData в asset directory и только после этого обращается к API панели:
- `GET /panel/api/xray/geodata/files` — панель должна увидеть оба требуемых файла;
- `POST /panel/api/xray/geodata/validate` — панель проверяет каждый `ext:` selector и наличие категории.

Команда должна выполняться **на том же сервере**, где запущена 3x-ui: запись в каталог ресурсов локальная, а не удалённая операция через API. Используется `ROUTEWEAVER_XRAY_ASSET_DIR`, `XRAY_LOCATION_ASSET`, `xray.location.asset`, `XUI_BIN_FOLDER` или каталог рядом с указанным Xray binary. Фактический путь обязан совпадать с путём, который использует процесс 3x-ui; если панель не видит файл, apply прекращается до изменения template.

Новые файлы публикуются атомарно под неизменяемыми именами. Уже существующий файл с тем же именем допускается только при совпадении полного SHA-256. При ошибке panel validation Xray config не меняется. При последующем rollback старый template продолжает ссылаться на старый alias; старые файлы сохраняются. Автоматическая очистка версий пока намеренно не реализована.