# Политика маршрутизации v1

## Порядок принятия решения

| Приоритет | Категория | Действие | Примечание |
|---:|---|---|---|
| 1 | Системные и защитные правила | Зависит от правила | Защищённые назначения не должны случайно попасть в VPN |
| 2 | `blocked` | BLOCK | Явный пользовательский запрет соединения |
| 3 | `private` | `policy.private_action` (`direct` или `block`) | Частные/special-use IP-сети, локальные домены и dotless hostnames; действие зависит от deployment context |
| 4 | `force-vpn` | VPN outbound | Явное пользовательское исключение |
| 5 | `force-direct` | DIRECT | Явное пользовательское исключение |
| 6 | `blocked-domains` | VPN outbound | Географическая блокировка домена |
| 7 | `blocked-ipv4` / `blocked-ipv6` | VPN outbound | Географическая блокировка IP/CIDR |
| 8 | Неизвестное назначение | DIRECT | Безопасное и предсказуемое значение по умолчанию |

## Важные различия

- `blocked` — это запрет соединения, а не геоблок-лист.
- `blocked-domains`, `blocked-ipv4`, `blocked-ipv6` — списки назначений, которые нужно направлять через VPN.
- `force-vpn` и `force-direct` — пользовательские правила. При конфликте Force VPN выигрывает.
- `private` — защищённая категория, но действие задаётся явно через `policy.private_action`: `direct` для клиентского split-tunnel сценария (сохранить доступ устройства к своей LAN) или `block` для server-side proxy/VPN ENTRY (не давать удалённым VPN-клиентам обращаться к localhost/LAN сервера). Если поле отсутствует, для обратной совместимости используется `direct`.
- В server-side proxy deployment используйте `private_action: "block"` и соответствующий `precedence` rule `private → block`. Не переносите server-side BLOCK на клиентское устройство как универсальное правило: локальная LAN пользователя обычно исключается из VPN на клиенте.
- Для доменов `private` включает `localhost`, суффиксы `.local`, `.lan`, `.home.arpa`, `.internal`, зарезервированные `.example`, `.invalid`, `.test`, `.localdomain`, а также dotless hostnames, соответствующие Xray matcher.
- Неизвестные назначения всегда получают DIRECT.

Для Xray Builder GeoIP-файл RouteWeaver является собственным набором категорий, а не stock `geoip.dat`. Он содержит `PRIVATE` (стандартные private/special-use CIDR для совместимости с существующими `geoip:private` finalRules) и `ROUTEWEAVER_PRIVATE` (те же стандартные CIDR плюс пользовательские сети из `private_networks`). Сгенерированное правило `geoip:ROUTEWEAVER_PRIVATE` получает выбранный `private_action`; server-side BLOCK не зависит от заполнения custom CIDR.

## Домены и IP

Доменные правила применяются к точному имени и его поддоменам. Например, запись `example.org` совпадает с `example.org` и `www.example.org`, но не с `notexample.org`.

IP-правила принимают отдельные адреса и CIDR. Списки IPv4 и IPv6 проверяются раздельно. IPv4-mapped IPv6 и нестандартные записи должны проходить нормализацию до включения в production-артефакты.

## Отказ VPN

RouteWeaver не должен превращать VPN-назначение в DIRECT при недоступности VPN outbound. Fail-closed должен обеспечиваться конечной Xray routing-конфигурацией: VPN-tag остаётся выбранным, а fallback на DIRECT не генерируется. Проверки этого поведения будут частью интеграционных тестов Xray.


### Международные домены (IDN)

RouteWeaver принимает международные доменные имена в Unicode и нормализует их через IDNA Lookup в ASCII A-label (punycode) до проверки и агрегации. Например, пример.рф преобразуется в xn--e1afmkfd.xn--p1ai. Дубликаты Unicode- и punycode-представлений сводятся к одной записи. URL, IP literals, wildcard и labels с неподдерживаемыми символами не становятся доменными правилами автоматически.
