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
    "domainStrategy": "IPIfNonMatch",
    "rules": []
  }
}
```

Доменные записи генерируются как `domain:example.org`: правило совпадает с доменом и его поддоменами. IP-адреса и CIDR передаются в `ip`.

## Порядок правил

1. `blocked` → настроенный block outbound.
2. `private` → DIRECT.
3. `force-vpn` → настроенный VPN outbound.
4. `force-direct` → DIRECT.
5. `blocked-domains` → VPN.
6. `blocked-ipv4` → VPN.
7. `blocked-ipv6` → VPN.
8. Финальное правило `network: "tcp,udp"` → DIRECT.

Финальное правило делает DIRECT явным default для TCP и UDP. Оно не зависит от того, какой outbound стоит первым в полном Xray config. QUIC работает поверх UDP и попадает под те же правила без отдельного транспортного типа.

## Domain strategy и DNS

Используется `IPIfNonMatch`: сначала Xray проверяет доменные правила, а если они не совпали, может разрешить домен во встроенном DNS и проверить IP-правила. Это необходимо, чтобы IP/CIDR-списки могли сработать для доменных назначений.

**Важно:** это поведение зависит от встроенного DNS Xray. До применения routing fragment администратор должен согласовать DNS upstream, DNS routing и защиту от DNS leaks. RouteWeaver проектирует централизованную DNS-политику, но ещё не генерирует полный DNS-блок Xray и не заменяет AdGuard Home.

## Outbound tags

Генератор не создаёт outbounds. Он использует только значения из `config/policy.yaml`:

- `direct` — должен указывать на реальный DIRECT outbound;
- `vpn` — должен указывать на нужный VPN EXIT outbound;
- `block` — должен указывать на outbound с поведением BLOCK (обычно blackhole).

Теги проверяются на непустые и уникальные значения. Наличие этих тегов в реальной Xray конфигурации пока не проверяется автоматически.

## Применение

`xray-routing.json` — фрагмент, а не полная конфигурация Xray. Не заменяйте им весь `config.json`. Deployment-адаптер должен будет:
- проверить, что все outbound tags существуют;
- корректно объединить правила с текущими системными/API правилами;
- сохранить правильный порядок;
- сделать backup;
- проверить итоговый JSON через закреплённый Xray-core binary;
- выполнить безопасный reload и предусмотреть rollback.

До появления такого адаптера generated fragment предназначен для просмотра и ручной проверки, а не для автоматической записи в production.
