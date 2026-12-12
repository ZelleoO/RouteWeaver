# Развёртывание RouteWeaver на личном VPN (RU ENTRY → FI EXIT)

Статус: deployment runbook в разработке. Это целевой сценарий RouteWeaver, а не утверждение, что production VPS уже подключены или изменены.

## Назначение

RouteWeaver управляет routing-data и routing rules на узле RU ENTRY. Существующий VPN outbound на RU ENTRY продолжает вести к FI EXIT; DIRECT остаётся прямым выходом. RouteWeaver не создаёт и не перенастраивает VLESS/REALITY, inbounds, outbounds, UUID, TLS/REALITY keys, клиентские подключения или сам каскад RU → FI.

AdGuard Home остаётся отдельной DNS-службой. На первом этапе RouteWeaver обязан сохранить существующий DNS object без изменений. DNS policy RouteWeaver нельзя включать в 3x-ui preview/apply, пока адаптер не получит безопасную поддержку merge и отдельные тесты.

## Предварительные условия

- Подтверждены ОС, архитектура, версия 3x-ui и версия Xray-core на RU ENTRY.
- Последнее известное состояние (запись от 2026-12-08): RU ENTRY принимает Happ subscription; на RU был добавлен outbound tag `fi-exit` (VLESS/TCP/REALITY) к FI EXIT, а DIRECT оставался первым. RU → FI TCP/443 проходил с задержкой около 17 ms. Это историческое состояние, не live-подтверждение на текущий день; перед изменением нужно заново выполнить read-only inspection.
- Известны фактические outbound tags для DIRECT и BLOCK только после live inspection. Не угадывать их имена; `fi-exit` — лишь последний зафиксированный tag VPN-to-FI.
- Сохранена внешняя резервная копия текущего Xray template/3x-ui базы и конфигурации AdGuard.
- Панель доступна только по HTTPS с проверкой сертификата; API token хранится в защищённом файле или переменной окружения.
- Есть консольный доступ к RU VPS на случай ручного восстановления.
- Проверены правила 3x-ui: адаптер сохраняет существующие operator routing rules в исходном порядке и добавляет RouteWeaver rules после них. Пользовательские правила сохраняют first-match precedence; не удалять и не переставлять их ради прохождения preview.

### Known compatibility risk from the last recorded RU configuration

The last recorded RU Xray state included existing private-IP and BitTorrent block rules. The 3x-ui adapter now preserves these operator-owned routing rules, byte-for-byte semantically and in their original order after the panel API rule; RouteWeaver rules are appended afterwards. Existing rules therefore keep first-match precedence and may intentionally override generated policy. A separate unresolved blocker remains: the stock `direct` outbound has an outbound-level private-IP BLOCK `finalRules` entry, which conflicts with the RouteWeaver `private → DIRECT` contract and still causes fail-closed refusal.

This is a real policy conflict, not a cosmetic template issue:
- Preserve BitTorrent blocking unless the operator explicitly changes that policy; it now remains ahead of generated RouteWeaver rules.
- Do not silently remove or reorder existing rules.
- Keep the existing private-IP routing BLOCK rule in its original position. Resolve the separate outbound-level `finalRules` conflict before preview/apply; do not silently delete it.
- Existing routing-rule preservation is now implemented and covered by tests. If the live template still contains the stock outbound-level `settings.finalRules` block for `geoip:private`, the adapter remains fail-closed and is not ready for production apply. Resolve that separate policy conflict explicitly before any live deployment.

## 1. Read-only reconnaissance

Сначала установить RouteWeaver CLI, затем выполнить:

```bash
routeweaver version
routeweaver inspect-3xui https://PANEL-HOST/PANEL-PATH
routeweaver diagnose-3xui https://PANEL-HOST/PANEL-PATH
```

Передать в рабочий handoff только версии, число inbounds, outbound tags и диагностические findings. Не передавать полный Xray template, API token, UUID, private keys или клиентские данные.

Read-only inspection не меняет конфигурацию панели.

## 2. Локальная конфигурация

Хранить файлы вне каталога установки и вне публичного Git-репозитория, например:

- /etc/routeweaver/policy.yaml
- /etc/routeweaver/sources.yaml
- /etc/routeweaver/overrides/
- /var/lib/routeweaver/

В policy.yaml указать реальные outbound tags, полученные на шаге 1. Значения direct/vpn/block из примера — placeholders, а не гарантированные теги 3x-ui.

Ручные списки размещаются в overrides. Для личного запуска можно начать с ручных overrides без внешних feeds. Не заполнять списки предположительными диапазонами IP: shared CDN и общие hosting networks создают риск ложной маршрутизации.

## 3. Local-use feeds и публичная публикация

Локальное использование источника и публичная перепубликация его данных — разные разрешения.

- Local-only source разрешён только при явном local_use_allowed и проверяемом local_use_evidence со scope feed-data-local-use.
- Такой источник может использоваться локальным RouteWeaver на VPN-сервере, но не может попасть в публичный routing-data Release.
- Публичный workflow дополнительно требует redistribution_allowed, commercial_use_allowed=true, share_alike=false и evidence со scope feed-data.
- Публичный workflow запускает validate-sources --publication до загрузки источников; local-only registry не должен попадать в config/sources.yaml публичного репозитория.
- Если upstream terms не разрешают даже локальное использование, источник остаётся disabled.

Проверка локального реестра:

```bash
routeweaver validate-sources /etc/routeweaver/sources.yaml
```

Проверка реестра для публичного выпуска (не использовать для локального-only реестра):

```bash
routeweaver validate-sources --publication config/sources.yaml
```

## 4. Сборка и проверка routing data

После подтверждения разрешённых источников и заполнения ручных overrides:

```bash
routeweaver validate-config /etc/routeweaver/policy.yaml
routeweaver validate-sources /etc/routeweaver/sources.yaml
routeweaver validate-lists /etc/routeweaver/policy.yaml
routeweaver update /etc/routeweaver/sources.yaml /var/lib/routeweaver /etc/routeweaver/policy.yaml
routeweaver verify /var/lib/routeweaver
```

Update должен завершиться успешно и создать content-addressed bundle. При ошибке источника разрешён только проверенный Last Known Good; не применять частичный или непроверенный bundle. Unresolved conflicts блокируют сборку.

## 5. Preview, offline validation и apply

Только после read-only inspection и подтверждения outbound tags:

```bash
export ROUTEWEAVER_3XUI_TOKEN='(load securely; do not paste into shell history)'
routeweaver plan-3xui https://PANEL-HOST/PANEL-PATH /var/lib/routeweaver /root/routeweaver-preview.json
routeweaver validate-3xui-preview /var/lib/routeweaver /root/routeweaver-preview.json /usr/local/bin/xray
```

Preview содержит полный Xray config и потенциально чувствительные данные. Хранить в каталоге с ограниченными правами, не прикладывать к PR/issues/logs.

Перед apply необходимо:
1. Проверить preview и diff вручную.
2. Убедиться, что inbounds, outbounds, DNS, transports, security settings и client credentials не изменились.
3. Подтвердить, что текущий template удовлетворяет fail-closed ограничениям адаптера.
4. Подготовить route-checks.json с ожидаемыми outbound для выбранных доменов/IP.
5. Сохранить внешний backup и иметь console recovery.

Форма команды (не запускать до отдельного подтверждения live apply):

```bash
routeweaver apply-3xui --confirm \
  https://PANEL-HOST/PANEL-PATH \
  /var/lib/routeweaver \
  /root/routeweaver-preview.json \
  /usr/local/bin/xray \
  /root/routeweaver-backup.json \
  /etc/routeweaver/route-checks.json
```

Apply должен подтвердить read-after-write, runtime health и все route assertions. При ошибке требуется verified rollback. RouteTest подтверждает выбор outbound, но не внешний IP или доставку трафика.

## 6. Внешняя network acceptance

После отдельного согласования тестового окна выполнить network acceptance через реальный Xray datapath:

- DIRECT egress должен соответствовать ожидаемому RU/direct IP.
- VPN egress должен соответствовать FI EXIT IP.
- При отказе FI outbound трафик Force VPN обязан завершаться ошибкой; DIRECT fallback запрещён.
- DNS UDP/TCP и DoH не должны показывать ISP/DIRECT resolver, если ожидается VPN DNS egress.
- IPv4 и IPv6 проверяются отдельно.
- HTTP/3 проверяется настоящим HTTP/3-only handshake через UDP-capable Xray datapath; routeTest и TCP SOCKS proxy не являются доказательством QUIC.
- Сохранить версию RouteWeaver/Xray/3x-ui, policy hash, ожидаемые egress и результаты тестов.

## 7. Регулярная эксплуатация

Только после успешной ручной сборки и внешней acceptance добавить systemd service/timer для обновления. Таймер должен:

- запускать update и verify;
- сохранять активный bundle при ошибке источника, конфликте или неуспешной проверке;
- не применять новые правила, если preview/offline validation/runtime verification не прошли;
- вести журналы без API token, UUID, полного Xray config или исходных секретов;
- сообщать об ошибках и возрасте Last Known Good;
- не выполнять самовольный live apply без явно согласованной модели активации.

## Что считается завершением VPN milestone

- На целевом RU ENTRY установлен RouteWeaver и подтверждены фактические версии/tags.
- Разрешённые local-use feeds и/или ручные overrides дают воспроизводимый локальный bundle.
- Bundle проверяется, preview валиден Xray той же версии, backup/rollback подтверждены.
- 3x-ui применяет policy, не теряя исходные inbounds/outbounds/DNS и прочие unmanaged settings.
- Реальный трафик проходит DIRECT/VPN как ожидается; VPN outage не вызывает DIRECT fallback.
- DNS, IPv4/IPv6 и настоящий HTTP/3 QUIC прошли acceptance.
- Регулярное обновление сохраняет LKG при ошибках.

До закрытия этих пунктов RouteWeaver не считать работающим на production VPN.
