# Генерация правил Xray-core

## Совместимость

Первая реализация генератора ориентирована на закреплённый Xray-core **v26.11.9**. Используются базовые поля RoutingObject и RuleObject: `domainStrategy`, `rules`, `domain`, `ip`, `network`, `outboundTag` и `ruleTag`.

Официальная документация:
- [Xray-core Routing](https://xtls.github.io/en/config/routing)
- [Xray-core routing configuration source](https://github.com/XTLS/Xray-core/blob/main/infra/conf/router.go)

## Формат

Builder генерирует JSON-фрагмент следующей формы:

```json
{
  "routing": {
    "domainStrategy": "IPOnDemand",
    "rules": []
  }
}
```

Доменные и IP-списки генерируются в `geosite.dat` и `geoip.dat`. Правила Xray ссылаются на пользовательские коды `geosite:ROUTEWEAVER_*` и `geoip:ROUTEWEAVER_*`. Domain и IP условия остаются отдельными правилами: Xray объединяет разные селекторы внутри одного правила по логике AND, поэтому смешивать домены и IP в одном объекте нельзя. Для локальных доменных имён (включая dotless hostnames) используется отдельный inline matcher, а private/special-use IP берутся из `geoip:ROUTEWEAVER_PRIVATE`.

## Порядок правил

1. `blocked` → настроенный block outbound.
2. `private` → DIRECT: `geoip:ROUTEWEAVER_PRIVATE` (встроенные special-use диапазоны + пользовательские private networks) и локальные доменные имена (`localhost`, `.local`, `.lan`, `home.arpa`, dotless hostnames и др.).
3. `force-vpn` → настроенный VPN outbound.
4. `force-direct` → DIRECT.
5. `blocked-domains` → VPN.
6. `blocked-ipv4` → VPN.
7. `blocked-ipv6` → VPN.
8. Финальное правило `network: "tcp,udp"` → DIRECT.

Финальное правило делает DIRECT явным default для TCP и UDP. Оно не зависит от того, какой outbound стоит первым в полном Xray config. QUIC работает поверх UDP и попадает под те же правила без отдельного транспортного типа.

## Domain strategy и DNS

Локальные домены и частные/special-use IP-сети направляются в DIRECT отдельными правилами до пользовательских Force VPN/Force Direct. Встроенный набор IP-сетей основан на системных special-use диапазонах Xray-core и дополняется сетями из `private_networks` и ручных overrides.

Используется `IPOnDemand`: когда Xray доходит до IP-правила, он разрешает домен во встроенном DNS и проверяет полученные IP. Это не переупорядочивает правила и не повышает приоритет IP-категории над более ранним совпавшим доменным правилом. Xray применяет правила последовательно: если домен совпал с `force-direct`, это правило завершает выбор маршрута до того, как будет рассмотрено более позднее правило `blocked-ipv4`/`blocked-ipv6`. Это соответствует утверждённой политике RouteWeaver: `force-direct` имеет приоритет над географическими IP-списками. Для IP-адреса без более раннего доменного совпадения географическое IP-правило направляет соединение через VPN. Не следует трактовать `IPOnDemand` как механизм межкатегорийного приоритета.

**Важно:** это поведение зависит от встроенного DNS Xray. До применения routing fragment администратор должен согласовать DNS upstream, DNS routing и защиту от DNS leaks. RouteWeaver генерирует базовый DNS-блок Xray для UDP/TCP/DoH и направляет встроенный DNS resolver через dns.tag к выбранному outbound. Это не перехватывает автоматически все DNS-запросы приложений и не заменяет AdGuard Home. DoT не поддерживается pinned Xray-core 26.11.9, DoQ local mode обходит routing; оба режима исключены из v1.

## Outbound tags

Генератор не создаёт outbounds. Он использует только значения из `config/policy.yaml`. Для работы правил с `geosite:`/`geoip:` рядом с Xray должны быть доступны созданные RouteWeaver `geosite.dat` и `geoip.dat`; без них соответствующие селекторы не разрешатся. Он использует только значения из `config/policy.yaml`:

- `direct` — должен указывать на реальный DIRECT outbound;
- `vpn` — должен указывать на нужный VPN EXIT outbound;
- `block` — должен указывать на outbound с поведением BLOCK (обычно blackhole).

Теги проверяются на непустые и уникальные значения при сборке. Команда `prepare-xray` дополнительно читает реальную Xray-конфигурацию и проверяет, что каждый outbound tag, используемый сгенерированными правилами, существует и не дублируется.

## Применение

`xray-routing.json` — фрагмент, а не полная конфигурация Xray. Не заменяйте им весь `config.json`. Deployment-адаптер должен будет:
- проверить, что все outbound tags существуют;
- корректно объединить правила с текущими системными/API правилами;
- сохранить правильный порядок;
- сделать backup;
- проверить итоговый JSON через закреплённый Xray-core binary;
- выполнить безопасный reload и предусмотреть rollback.

До появления такого адаптера generated fragment предназначен для просмотра и ручной проверки, а не для автоматической записи в production.


## Проверка синтаксиса

CI скачивает официальный архив Xray-core v26.11.9, проверяет его SHA-256, генерирует GeoData и запускает `xray run -test` на полной тестовой конфигурации с production-фрагментом RouteWeaver и реальными `geosite:`/`geoip:` selectors. Это проверяет загрузку пользовательских кодов и совместимость синтаксиса с закреплённой версией ядра, но не заменяет проверку реальных outbound tags и DNS-поведения конкретного сервера.

## Интеграционная проверка выбора маршрута

CI дополнительно запускает закреплённый Xray-core как реальный локальный SOCKS5 proxy и отправляет через него TCP- и UDP-запросы. Тест проверяет выбранный outbound по фактическим debug-логам Xray, а не только по порядку JSON-правил.

Проверяемые сценарии:
- blocked домен, пересекающийся с Force VPN, → BLOCK;
- blocked IPv4 и IPv6, в том числе пересекающиеся с географическим IPv6-списком, → BLOCK;
- PRIVATE hostname, даже если он одновременно включён в Force VPN → DIRECT;
- Force VPN домен, пересекающийся с Force Direct, → VPN;
- Force Direct домен, DNS host которого входит в blocked-ipv4, → DIRECT;
- географически заблокированный домен → VPN;
- сырой IPv4 из blocked-ipv4 → VPN;
- сырой IPv6 из blocked-ipv6 → VPN;
- неизвестный домен с разрешённым DNS-ответом вне списков → DIRECT по умолчанию;
- UDP/443: Force Direct против IP-списка, географический домен и сырой IPv4;
- VPN outbound намеренно настроен на недоступный локальный SOCKS endpoint: выбранный маршрут остаётся VPN, автоматического перехода на DIRECT нет.

Это подтверждает семантику выбора outbound для перечисленных TCP/UDP сценариев в Xray-core v26.11.9. UDP/443 проверяет транспортный путь, используемый QUIC, но не выполняет полноценный QUIC handshake. Отдельно проверены реальные DNS-запросы Xray через локальные контролируемые upstream по UDP, TCP и HTTPS/DoH: каждый upstream возвращает адрес из blocked-ipv4, после чего IPOnDemand выбирает VPN outbound. DoH проверяется через локальный HTTPS endpoint с доверенным тестовым сертификатом и HTTP/2; harness дополнительно подтверждает, что запрос действительно достиг DoH endpoint. DoT fixture удалён: pinned Xray-core 26.11.9 не реализует tls:// DNS upstream scheme. Статические hosts mapping используются для отдельных конфликтных сценариев. Дополнительно тестируется TLS SNI и HTTP Host sniffing: Xray получает ClientHello или HTTP-запрос с Force VPN доменом при исходном IP-назначении и выбирает VPN outbound. Тест не подтверждает работу публичных DNS upstream, отсутствие DNS leaks в реальной сети или полноценный QUIC handshake. DoT/DoQ не являются поддерживаемыми routed DNS upstream в v1.


## Безопасная подготовка конфигурации

Команда `prepare-xray <data-root> <xray-config> <xray-binary> <new-stage-dir>`:
1. Проверяет latest release и все контрольные суммы через `verify`.
2. Читает полную конфигурацию Xray и проверяет наличие outbound tags, на которые ссылается RouteWeaver.
3. Отказывается объединять правила, если в исходной конфигурации уже есть непустой `routing.rules`: приоритет существующих правил нельзя безопасно угадать.
4. Создаёт отдельный staging-каталог с полной конфигурацией и парой GeoData.
5. Запускает указанный бинарный файл Xray с `run -test` и `XRAY_LOCATION_ASSET`, указывающим на staging assets.

Staging-каталог должен отсутствовать: команда создаёт временный каталог рядом с целевым, проверяет его Xray и атомарно переименовывает в целевой путь только после успешной проверки. Если проверка не проходит, временный каталог удаляется; существующий путь не затрагивается. Исходный config, live-файлы и службы не изменяются; backup, установка, reload и rollback в этой версии не выполняются. После успешной проверки администратор должен отдельно изучить staged config и только затем решать, как внедрять его в свою схему.
