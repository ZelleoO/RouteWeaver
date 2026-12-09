# DNS-политика и проверки утечек

RouteWeaver не является DNS-сервером и не заменяет AdGuard Home. Он генерирует согласованный с Xray DNS-блок и явное правило маршрутизации DNS-upstream через выбранный outbound.

## Поддерживаемые routed upstream

В необязательном разделе `dns` файла policy можно задать:

```yaml
dns:
  route: vpn
  tag: routeweaver-dns
  query_strategy: UseIP
  servers:
    - address: "https://1.1.1.1/dns-query"
      timeout_ms: 4000
```

Поддерживаются режимы встроенного DNS Xray, которые проходят через routing:
- UDP: IP literal, например `1.1.1.1` (порт по умолчанию 53; можно задать `port`).
- TCP: `tcp://1.1.1.1:53`.
- DoH: `https://1.1.1.1/dns-query`.

IP literal для upstream обязателен, чтобы bootstrap не зависел от DNS, который настраивается этой же политикой. Для DoH требуется IP endpoint с действительным TLS-сертификатом/SAN.

Xray использует `dns.tag` как внутренний inbound tag; RouteWeaver добавляет первое routing rule с `inboundTag`, направляющее эти запросы через явно выбранный DIRECT или VPN outbound. VPN-направленный DNS не должен иметь альтернативный DIRECT fallback.

## Не поддерживаемые режимы

- DoT (`tls://`) не поддерживается встроенным DNS upstream parser Xray; RouteWeaver отклоняет этот scheme вместо генерации заведомо невалидного конфига.
- DoQ (`quic+local://`) в Xray является local mode и обходит routing component. Поэтому он несовместим с требованием явно направлять DNS через выбранный outbound и отклоняется.
- `https+local://` и `tcp+local://` также обходят routing и не принимаются в routed policy.

См. [официальную документацию Xray DNS](https://xtls.github.io/en/config/dns.html).

## Безопасность merge

Для обычного Xray `prepare-xray` не перезаписывает существующий DNS-блок без явного `dns.replace_existing: true`. При подтверждённой замене заменяется весь DNS object, поэтому до включения параметра нужно вручную перенести нужные hosts, servers и прочие параметры. DNS tag не может совпадать с существующим inbound tag или зарезервированным tag `api`.

3x-ui preview может добавить DNS object, только если в template его нет. Он намеренно отказывается заменять уже существующий DNS object даже при `dns.replace_existing: true`: панель может нормализовать и переписывать конфигурацию. Для такого случая DNS следует мигрировать вручную и повторно получить чистый template.

## Матрица проверок

| Сценарий | Что подтверждать |
|---|---|
| DNS UDP/TCP/DoH | Запросы проходят через выбранный outbound, без неожиданного fallback |
| Прямой IPv4/IPv6 | Проверка IP-маршрута без DNS |
| Domain + resolved IP | Соответствие доменного правила и фактического соединения |
| VPN unavailable | DNS-upstream, настроенный через VPN, не должен уходить в DIRECT |
| QUIC приложения | Реальный QUIC handshake проверяется отдельно от DNS-over-QUIC |

DoH, DoT и DoQ нельзя считать взаимозаменяемыми. DNS policy не доказывает, что доменное имя будет известно Xray для каждого соединения: нужны отдельные проверки sniffing, DNS mapping, кеширования, приложений с собственным DNS и соединений по IP. Настоящие внешние egress и DNS leak проверки не заменяются `xray -test`.
