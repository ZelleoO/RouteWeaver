# Внешняя network acceptance matrix

Этот набор нужен для **реального** тестирования RouteWeaver/Xray на клиенте, где уже включён Xray TUN/transparent routing или другой UDP-capable datapath. Он намеренно не запускается в обычном GitHub CI: без контролируемого DIRECT/VPN egress CI не может подтвердить правильность внешнего IP и отсутствие утечек.

## Подготовка

1. Запусти Xray с конфигурацией, собранной RouteWeaver.
2. Убедись, что весь системный TCP/UDP трафик проходит через тестируемый Xray datapath.
3. Определи ожидаемый внешний IPv4 адрес для текущего профиля (DIRECT или VPN).
4. Установи curl с поддержкой HTTP/3 и утилиту dig.
5. Запусти скрипт из корня репозитория. Все HTTP(S)-пробы принудительно используют `curl --noproxy "*"`: переменные `HTTP_PROXY`, `HTTPS_PROXY` и `ALL_PROXY` не должны перенаправлять проверки через отдельный прокси, иначе измерялся бы выход прокси, а не проверяемый Xray/TUN datapath:

```bash
EXPECTED_EGRESS_IPV4=203.0.113.10 \
EXPECTED_DNS_EGRESS_IPV4=203.0.113.10 \
EXPECTED_QUIC_EGRESS_IPV4=203.0.113.10 \
./scripts/network_acceptance.sh
```

Укажи реальные адреса тестируемого egress; 203.0.113.10 — только документационный placeholder из TEST-NET-3.

## Тайм-ауты и диагностика

- Все HTTPS/DoH/HTTP3 curl-запросы ограничены `NETWORK_PROBE_TIMEOUT_SECONDS` (по умолчанию 20 секунд, допустимо 1–120) и используют `--noproxy "*"`, игнорируя proxy environment variables.
- DNS UDP/TCP TXT-запросы ограничены одним повтором и тайм-аутом 3 секунды через `dig +time=3 +tries=1`.
- Проверка VPN outage имеет отдельный `VPN_OUTAGE_TIMEOUT_SECONDS` (по умолчанию 10, допустимо 1–60); она не наследует общий probe timeout.
- Некорректные значения тайм-аутов завершают скрипт до сетевых запросов с кодом конфигурационной ошибки.

## Что проверяет скрипт

- HTTPS egress: api.ipify.org должен вернуть ожидаемый внешний IPv4; запрос принудительно использует `curl --ipv4`, чтобы dual-stack DNS не превратил IPv4-проверку в случайную проверку IPv6.
- DNS egress: TXT query к whoami.cloudflare.com через Cloudflare authoritative DNS по UDP и TCP должен показать ожидаемый IPv4 source IP; эти две пробы принудительно используют `dig -4`. Отдельная IPv6 DNS-проба использует `dig -6`. Дополнительно curl выполняет HTTPS-запрос, разрешая api.ipify.org через Cloudflare DoH endpoint.
- QUIC: curl выполняет HTTP/3-only запрос к Cloudflare trace endpoint с принудительным IPv4 (`--ipv4`); скрипт проверяет negotiated HTTP version 3 и egress IP в ответе.
- Опционально IPv6 egress и DNS source IP можно проверить, задав EXPECTED_EGRESS_IPV6 и EXPECTED_DNS_EGRESS_IPV6; HTTPS-проба использует `curl --ipv6`, DNS-проба — `dig -6`.

Скрипт нужно запускать отдельно для DIRECT и VPN профилей, меняя ожидаемые адреса и активную policy.

Для проверки fail-closed при отказе VPN можно задать `VPN_OUTAGE_PROBE_URL` — URL, заведомо доступный напрямую, но принудительно направленный policy через VPN. Эта проба всегда использует IPv4 (`curl --ipv4`). Если в datapath включён IPv6, дополнительно задай `VPN_OUTAGE_PROBE_URL_IPV6`; эта проба принудительно использует `curl --ipv6`. Так успешный IPv6 путь не сможет скрыть DIRECT fallback по IPv4 и наоборот. Для каждого семейства используй endpoint, заранее проверенный как доступный напрямую. Отключи VPN outbound (не DIRECT), оставив остальную сеть рабочей, и запусти скрипт:

```bash
EXPECTED_EGRESS_IPV4=<DIRECT_IPV4> \
VPN_OUTAGE_PROBE_URL=https://known-reachable-force-vpn.example/health \
VPN_OUTAGE_TIMEOUT_SECONDS=10 \
./scripts/network_acceptance.sh
```

Для dual-stack дополнительно задай `VPN_OUTAGE_PROBE_URL_IPV6=https://known-reachable-force-vpn-v6.example/health`; эта проверка принудительно использует `curl --ipv6`.

Скрипт требует HTTPS для обоих outage URL и ожидает именно connection refused/unreachable (curl exit 7) или timeout (exit 28) отдельно для каждой включённой адресной семьи. Успешный HTTP-запрос (в том числе HTTP 4xx/5xx) означает, что destination остался доступен, и проверка падает. DNS, TLS и прочие ошибки считаются inconclusive и также завершают проверку ошибкой. Используй endpoint, который предварительно проверен как доступный по DIRECT; иначе сетевой отказ endpoint-а может дать ложноположительный результат. Это ручная проверка: скрипт не отключает VPN сам и не меняет конфигурацию Xray. Для DNS source check используется специальный TXT endpoint; см. Cloudflare debug endpoint docs и VPNalyzer DNS-leak test example:
- https://developers.cloudflare.com/dns/troubleshooting/dns-debug-endpoints/
- https://www.ndss-symposium.org/wp-content/uploads/F285-VPNalyzer-Slides.pdf#page=46
Для HTTP/3-only curl см. https://curl.se/docs/http3.html.

## Критерии приёмки

| Проверка | Успех |
|---|---|
| HTTPS IPv4 | совпадает с ожидаемым DIRECT/VPN IP |
| DNS UDP/TCP source IP | оба запроса совпадают с ожидаемым DNS egress IP, не ISP IP |
| DoH | запрос через cloudflare-dns.com/dns-query завершается, egress совпадает с ожидаемым IP |
| QUIC | curl сообщает HTTP/3 (version 3), ответ содержит ожидаемый egress IP |
| IPv6 (если включён) | совпадает с ожидаемым IPv6 egress |
| VPN outage fail-closed | IPv4 и optional IPv6 независимо завершаются connection refused/unreachable (7) или timeout (28) при выключенном VPN |
| VPN outage | трафик VPN policy завершается ошибкой; не появляется DIRECT fallback |

Важно: curl --socks5-hostname предназначен для TCP proxying и не является доказательством QUIC через UDP. Для QUIC запускай тест через Xray TUN/transparent routing или другой проверенный UDP-capable datapath. Локальные route assertions и UDP/443 tests не заменяют реальный QUIC handshake.

## Ограничения

Этот скрипт пока является manual acceptance tool. Он не был выполнен против production VPN endpoints RouteWeaver, поэтому внешние egress, DNS leak и QUIC handshake остаются открытыми release gates. Сохраняй вывод скрипта вместе с версией Xray, RouteWeaver, policy и ожидаемыми адресами.

В CI запускаются детерминированные fixture tests `scripts/test_network_acceptance.py` с подменёнными `curl` и `dig`. Они проверяют ветвления скрипта и корректное отклонение mismatch/inconclusive результатов; они **не** выполняют реальные сетевые запросы и не закрывают external network acceptance gate.
