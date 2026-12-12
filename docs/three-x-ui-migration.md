# Ручная миграция routing template 3x-ui для RouteWeaver

Статус: проект процедуры; не является автоматическим migrator и не подтверждён real-panel E2E.

## Назначение

Stock 3x-ui template может содержать собственные routing rules (например, `geoip:private` и BitTorrent) и outbound `settings.finalRules`. RouteWeaver не имеет права молча удалять их или менять их порядок: это способно изменить доступ к локальным сетям, DNS, API панели и пользовательскому трафику.

RouteWeaver сохраняет системное API-rule 3x-ui первым, а все существующие operator-owned routing rules — в исходном порядке сразу после него. Сгенерированные RouteWeaver rules добавляются в конец. Из-за first-match semantics пользовательские rules имеют приоритет над RouteWeaver policy. Автоматическое изменение outbound `settings.finalRules` не поддерживается. Действие категории `private` задаётся deployment-профилем: `direct` для клиентского split-tunnel или `block` для server-side proxy/VPN ENTRY.

## Обязательные условия

- Работать сначала на отдельной disposable 3x-ui панели с той же версией и тем же Xray-core, что и целевая система.
- Перед любыми изменениями создать штатный backup панели и отдельную копию полного Xray template, включая `outboundTestUrl`. Не публиковать эти файлы и не передавать их в CI.
- Не использовать production API write до завершения real-panel E2E и отдельного review миграции.
- Сохранить возможность штатного восстановления через интерфейс панели.

## Порядок ручного согласования

1. **Снять исходное состояние.** Зафиксировать версию 3x-ui, версию Xray-core, outbound tags, DNS settings, routing rules и outbound `settings.finalRules`. Хранить значения только в защищённом месте.
2. **Запустить диагностику.** Выполнить `routeweaver diagnose-3xui <panel-url>`. Диагностика read-only; она перечисляет известные блокеры, но не оценивает неизвестные поля/расширения.
3. **Сохранить API rule.** Единственное правило `inboundTag=api` → `outboundTag=api` должно остаться первым. Не удалять и не переименовывать API inbound/outbound.
4. **Проверить дополнительные routing rules по одному.** Определить назначение и область действия каждого правила. Адаптер сохраняет эти правила в исходном порядке и добавляет RouteWeaver rules после них; поэтому пользовательские rules остаются приоритетными исключениями. BitTorrent rule не превращается в общий BLOCK и не удаляется. Неизвестные правила всё равно требуют ручного review перед live apply.
5. **Сверить private-policy с deployment context.** Для server-side RU ENTRY используйте `private_action: "block"` и `precedence` с `private → block`: это защищает localhost и сети, доступные с VPN-сервера, от удалённых клиентов. В 3x-ui template подтверждённое `geoip:private` → `blackhole` правило должно стоять сразу после API-rule; если оно отсутствует или находится ниже других operator rules, adapter завершает preview/apply fail-closed. Для клиентского split-tunnel оставляйте `private_action: "direct"` — локальные сети самого пользовательского устройства должны обходить туннель на клиенте. Если `direct` outbound содержит `settings.finalRules`, блокирующее `geoip:private`, это совместимо с server-side `private_action: block` при условии, что сгенерированные private rules направлены в подтверждённый `blackhole` outbound. Для `private_action: direct` такой finalRule несовместим; в этом случае RouteWeaver отказывает в preview/apply. Никакое finalRule автоматически не удаляется.
6. **Проверить DNS save-time transforms.** Если DNS outbound содержит числовой `qType: 0`, текущий закреплённый save path 3x-ui переписывает значение. Не менять его вручную наугад: привести к форме, которую сохраняет целевая версия панели, затем повторно считать template и проверить семантику.
7. **Проверить outbound tags.** Все теги должны быть непустыми и уникальными. Должны существовать DIRECT, VPN и BLOCK outbounds, соответствующие конфигурации RouteWeaver; фактические имена задаются в policy/config и должны совпадать с panel template.
8. **Повторить диагностику.** Продолжать только когда нет известных блокеров. Нулевое число findings не доказывает runtime-совместимость.
9. **Собрать preview и проверить Xray.** Выполнить `plan-3xui`, затем `validate-3xui-preview` с Xray binary той же версии. Сравнить preview с исходным template: все поля, кроме согласованных `routing.rules` и `routing.domainStrategy`, должны остаться неизменными.
10. **Выполнить тестовую транзакцию на disposable панели.** Проверить успешное применение, read-after-write, рестарт Xray, потерю API-ответа после сохранения, runtime failure, автоматический rollback и ручное восстановление. Сравнить полный template до/после/после rollback.
11. **Только после отдельного review** можно рассматривать применение на production. Это не является разрешением на production write в рамках текущей разработки.

## Критерии остановки

Немедленно остановить миграцию, если:

- назначение или область действия любого существующего правила неизвестны;
- private network access не согласован с моделью угроз;
- требуется удалить правило без проверенного эквивалента;
- panel template меняется параллельно с preview/apply;
- read-after-write не совпадает с ожидаемым template;
- Xray не возвращается в исходное runtime state;
- rollback не подтверждён полным read-back.

В этих случаях сохранить backup, не пытаться обходить guard-функции и восстановить панель штатным способом.

## Что остаётся вне v1

Сохранение существующих routing rules в неизменном порядке и их проверка при guarded apply реализованы. Вне v1 остаются автоматическая semantic migration конфликтующих outbound `settings.finalRules`, полная version matrix и real-panel E2E на stock template с такими правилами. Пока private-IP `finalRules` conflict не разрешён явно, RouteWeaver намеренно отказывает в apply.
