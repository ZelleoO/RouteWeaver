# GeoSite и GeoIP

RouteWeaver генерирует бинарные `geosite.dat` и `geoip.dat` в protobuf wire format, соответствующем `common/geodata/geodat.proto` закреплённого Xray-core v26.11.9.

## Содержимое

Каждая непустая техническая категория записывается отдельной записью GeoSite или GeoIP. Код категории детерминирован и имеет префикс `ROUTEWEAVER_`:

| Категория RouteWeaver | GeoSite code | GeoIP code |
|---|---|---|
| `blocked` | `ROUTEWEAVER_BLOCKED` | `ROUTEWEAVER_BLOCKED` |
| `force-vpn` | `ROUTEWEAVER_FORCE_VPN` | `ROUTEWEAVER_FORCE_VPN` |
| `force-direct` | `ROUTEWEAVER_FORCE_DIRECT` | `ROUTEWEAVER_FORCE_DIRECT` |
| `blocked-domains` | `ROUTEWEAVER_BLOCKED_DOMAINS` | — |
| `blocked-ipv4` | — | `ROUTEWEAVER_BLOCKED_IPV4` |
| `blocked-ipv6` | — | `ROUTEWEAVER_BLOCKED_IPV6` |

Домены сериализуются с типом protobuf `Domain` (Xray enum value 2). CIDR записывается как бинарный IP-адрес и длина префикса. Пустые категории не создают пустых записей.

## Файлы релиза

`geosite.dat` и `geoip.dat` находятся рядом с `aggregation.json`, `manifest.json` и `xray-routing.json`. Их SHA-256 указывается в manifest и `SHA256SUMS`; содержимое обоих файлов входит в идентификатор bundle, поэтому изменение только GeoData создаёт новую версию артефактов.

## Важное ограничение

На этом этапе GeoData генерируется и публикуется как отдельные Xray-совместимые assets. Текущий routing JSON всё ещё содержит inline domain/IP selectors. Следующий этап — переключить генератор на `geosite:ROUTEWEAVER_*` и `geoip:ROUTEWEAVER_*` и проверить итоговую полную конфигурацию реальным Xray-core v26.11.9 с этими файлами в asset directory.

RouteWeaver не скачивает и не перепаковывает сторонние GeoSite/GeoIP базы автоматически. Сгенерированные assets содержат только данные, прошедшие текущую агрегацию и лицензионную проверку источников.