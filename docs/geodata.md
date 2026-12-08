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

CI генерирует тестовые assets и запускает закреплённый Xray-core v26.11.9 с `XRAY_LOCATION_ASSET`, проверяя загрузку пользовательских `geosite:` и `geoip:` селекторов. Это runtime smoke test формата и загрузки файлов.

Production routing JSON использует `geosite:ROUTEWEAVER_*` и `geoip:ROUTEWEAVER_*` selectors. Локальные доменные имена остаются inline, чтобы поддерживать dotless hostnames и локальные суффиксы. При отсутствии или повреждении GeoData Xray должен не проходить runtime validation; deployment-адаптер обязан проверять assets до применения конфигурации.

`ROUTEWEAVER_PRIVATE` формируется отдельно от агрегированных источников: в него попадают встроенные защищённые special-use диапазоны и пользовательские private networks из policy. Те же эффективные диапазоны добавляются в inline private IP rules.

RouteWeaver не скачивает и не перепаковывает сторонние GeoSite/GeoIP базы автоматически. Сгенерированные assets содержат только данные, прошедшие текущую агрегацию и лицензионную проверку источников.