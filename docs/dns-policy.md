# DNS-политика и проверки утечек

RouteWeaver не является DNS-сервером и не заменяет AdGuard Home. При наличии секции `dns` в policy Builder генерирует Xray `dns` object и отдельное routing rule для внутренних DNS-запросов Xray.

## Пример

```yaml
dns:
  route: vpn                 # vpn или direct
  tag: routeweaver-dns        # уникальный tag для inboundTag
  query_strategy: UseIP
  replace_existing: false
  servers:
    - address: "https://1.1.1.1/dns-query"
      timeout_ms: 4000
    - address: "tls://1.1.1.1:853"
```

- Xray получает `dns.tag`; RouteWeaver создаёт первое routing rule с `inboundTag` этого значения.
- `route: vpn` направляет upstream DNS через VPN outbound. `route: direct` явно направляет его через DIRECT.
- `disableFallback` автоматически включён: при отказе настроенных upstream Xray не должен незаметно переходить на системный DNS resolver.
- Если исходный Xray config уже содержит `dns` block, Prepare откажется его перезаписывать, пока `replace_existing: true` явно не задано.
- DNS policy отсутствует по умолчанию: существующий DNS config сохраняется без изменений.

## Поддерживаемые upstream

- UDP: IP literal, стандартный порт 53 или `port` в policy.
- TCP: `tcp://IP:port`.
- DNS over HTTPS: `https://IP/path`.

Для upstream используйте IP-literal addresses, чтобы не создавать bootstrap DNS recursion. DNS server hostnames намеренно не принимаются без отдельного bootstrap design.

**DoT и DoQ не включены в v1 routed DNS policy.** DoT пока не прошёл воспроизводимую live-интеграцию на закреплённом Xray-core. **DoQ не включён в routed DNS policy.** Документация Xray описывает `quic+local://` как local mode, который обходит обычную routing system. RouteWeaver не будет выдавать такой режим за DNS-over-QUIC через VPN. QUIC как транспорт пользовательского трафика проверяется отдельно.

## Что именно покрывает policy

Эта секция управляет upstream для встроенного DNS resolver Xray. Она сама по себе не перехватывает все DNS-запросы приложений, которые используют собственный resolver, DoH или прямые IP-адреса. Для полной защиты нужно направить клиентские DNS-запросы в Xray DNS и проверить поведение конкретных приложений.

## Матрица тестирования

| Сценарий | Что проверяем |
|---|---|
| DNS UDP/TCP | Резолвинг и выбранный outbound для DNS upstream |
| DoH | HTTPS DNS upstream и выбранный outbound |
| DoT | TLS DNS upstream и выбранный outbound |
| DNS tag | Внутренние DNS-запросы совпадают с первым inboundTag rule |
| Existing DNS block | Prepare сохраняет исходный блок или требует явный replace_existing |
| VPN unavailable | Нет fallback на системный resolver или DIRECT |
| QUIC | Отдельный UDP/QUIC handshake test; не подменять его DNS DoQ |

## Ограничения

Локальный Xray `-test` проверяет синтаксис и совместимость конфигурации, но не подтверждает доступность публичного upstream, отсутствие DNS leaks, внешний IP, QUIC handshake или поведение приложений. Эти проверки требуют контролируемых внешних endpoint-ов и реального тестового Xray окружения.
