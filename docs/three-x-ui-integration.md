# Интеграция RouteWeaver с 3x-ui

Статус: экспериментальный guarded apply реализован; изолированный real-panel E2E прошёл для 3x-ui 3.12.0 и Xray-core 26.11.9 с проверкой активного route selection. Production-ready интеграция и матрица версий ещё не подтверждены.

## Цель

Адаптер должен применять только управляемую RouteWeaver часть Xray routing policy через официальный API 3x-ui, не перезаписывая inbounds, outbounds, DNS, transport/security settings, subscriptions и другие настройки панели.

Интеграция с 3x-ui — самостоятельный deployment target. Она не должна быть обязательной для использования RouteWeaver с обычным Xray-core.

## Проверенный API-контракт

Проверена официальная документация и реализация репозитория [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui) на commit `03f9c1da16edaa772e1687cc0e76859e6a373a80` (9 декабря 2026).

В API docs на этом commit указано:

- programmatic authentication через Bearer token, создаваемый в Settings → Security → API Token;
- получение текущего Xray config template: `POST /panel/api/xray/`;
- контроллер на проверенном commit вызывает `jsonObj(c, string(result), nil)`, поэтому внешний `obj` фактически является JSON-строкой, содержащей JSON-объект ответа; внутри `xraySetting` сериализуется как `json.RawMessage` (JSON object). Документация/старые клиенты могут представлять внешний `obj` объектом, а `xraySetting` строкой. Клиент RouteWeaver принимает обе формы на обоих уровнях и нормализует их в raw JSON;
- сохранение полного Xray JSON template: `POST /panel/api/xray/update`;
- `update` принимает form fields `xraySetting` и необязательный `outboundTestUrl`.

В исходном коде контроллера `internal/web/controller/xray_setting.go` на том же commit подтверждено, что `updateSetting` сначала сохраняет переданный полный JSON через `SaveXraySetting`, затем при запущенном Xray вызывает `RestartXray(false)`. Это означает, что API write не является безопасной транзакцией: сохранение в базе и перезапуск — отдельные операции, а ошибка перезапуска не гарантирует автоматического восстановления прежнего шаблона.

API docs и реализация должны быть повторно проверены перед поддержкой каждой новой версии 3x-ui. Нельзя считать внутренние endpoint names стабильным публичным контрактом без version pinning.

## Принципы безопасности

1. **Read before write.** Никогда не отправлять шаблон, собранный только из примера RouteWeaver. Сначала получить фактический полный template из панели.
2. **Preserve unknown fields.** Парсить JSON как структуру с сохранением неизвестных полей; менять только согласованные поля routing.
3. **No silent replacement.** Адаптер требует, чтобы в текущем template уже было ровно одно системное правило 3x-ui для `inboundTag=api` → `outboundTag=api`, и сохраняет его первым без изменений. Если правила нет, адаптер отказывается: `SaveXraySetting` автоматически добавляет его при записи, что сделало бы точный rollback невозможным. Любые дополнительные routing rules, включая стандартные правила `geoip:private` и `bittorrent`, пока приводят к отказу: их безопасное объединение с политикой RouteWeaver не реализовано.
4. **Outbound validation.** Проверить, что outbound tags, на которые ссылаются generated rules, существуют в актуальном panel template.
5. **Preview first.** По умолчанию выполнять read-only plan/diff. Live write требует отдельного явного флага/подтверждения.
6. **Backup before write.** Сохранить исходный полный template в локальный backup до отправки изменений. Файл содержит чувствительные данные и должен создаваться с ограниченными правами, исключаться из Git и никогда не отправляться в логи.
7. **TLS / loopback boundary.** Для любого удалённого адреса Bearer token передаётся только по HTTPS с проверкой сертификата. HTTP разрешён исключительно для `localhost`, `127.0.0.1` и `::1`; для `localhost` соединение принудительно устанавливается только на разрешённый loopback IP, а HTTP proxy отключён. HTTP к LAN/private/public IP, wildcard или другим DNS-именам запрещён. Проверку TLS для HTTPS отключать нельзя.
8. **No credentials in args/logs.** Token считывается из переменной окружения или запрашивается со скрытым вводом в интерактивном терминале; никогда не передаётся как CLI positional argument и не печатается.
9. **Bounded HTTP.** Таймауты, лимит response body, запрет redirect на другой origin, только HTTP methods/paths из allowlist.
10. **Verify after apply.** После write повторно прочитать конфигурацию, сравнить её с ожидаемым результатом, проверить состояние Xray через доступный panel status endpoint и подтвердить runtime readiness.
11. **Rollback is explicit.** При неуспехе отправить сохранённый прежний template обратно и повторно проверить результат. Если rollback не подтверждён, завершиться с отдельным критическим кодом и оставить backup для ручного восстановления.

## Предлагаемый workflow

1. Проверить base URL (HTTPS для удалённого адреса либо HTTP только для loopback), API token и версию 3x-ui.
2. Получить текущий template через `POST /panel/api/xray/`.
3. Проверить envelope, разобрать `obj.xraySetting`, сохранить точную копию для backup.
4. Загрузить проверенный RouteWeaver bundle и сформировать generated routing fragment.
5. Сверить outbound tags с текущим template.
6. Сравнить текущие routing rules с целевыми. Разрешить только единственное известное внутреннее API-rule; при любых других правилах остановиться и запросить отдельную стратегию миграции.
7. Сформировать diff и preview. Без apply-флага завершить read-only.
8. При явном apply-флаге сохранить backup с правами владельца-only.
9. Отправить полный обновлённый JSON через `POST /panel/api/xray/update`, сохранив все прочие поля и `outboundTestUrl`.
10. Повторно прочитать template и проверить сохранённые значения.
11. Проверить runtime status. Если apply или health check неуспешен, восстановить backup через тот же endpoint и проверить rollback.
12. Вывести понятный итог: applied, rolled_back или rollback_failed.

## Важное ограничение

У API `/panel/api/xray/update` наблюдаемое поведение — сохранение полного Xray template и перезапуск работающего Xray. Сам endpoint не предоставляет транзакцию «сохранить → проверить → автоматически вернуть предыдущее значение». Поэтому гарантию rollback должен обеспечивать RouteWeaver, а не предполагать её наличие в панели.

Это описание фиксирует первоначальный read-only этап. Сейчас guarded apply реализован и проверяется только на disposable real-panel E2E; к production-панели RouteWeaver в ходе разработки не подключался и не отправлял API write calls.

## Обязательные тесты до live-интеграции

- корректная обработка Bearer auth и отказа 401/403;
- корректная обработка API envelope и JSON-string config;
- отказ при пустом, невалидном или чрезмерно большом ответе;
- сохранение неизвестных полей, inbounds, outbounds, DNS и outboundTestUrl;
- отказ при отсутствующих outbound tags;
- отказ при существующих неуправляемых routing rules;
- diff без изменения исходного config;
- backup создаётся до write, с безопасными permissions;
- write timeout / connection reset / API error;
- read-after-write mismatch;
- health check failure;
- rollback success и rollback failure;
- отсутствие token, UUID и приватных значений в логах;
- end-to-end тест на изолированной тестовой 3x-ui панели с закреплённой версией.

## Источники контракта

- [3x-ui API endpoint documentation](https://github.com/MHSanaei/3x-ui/blob/03f9c1da16edaa772e1687cc0e76859e6a373a80/frontend/src/pages/api-docs/endpoints.ts)
- [3x-ui Xray settings controller](https://github.com/MHSanaei/3x-ui/blob/03f9c1da16edaa772e1687cc0e76859e6a373a80/internal/web/controller/xray_setting.go)
- [3x-ui outbound/routing operations](https://github.com/MHSanaei/3x-ui/blob/03f9c1da16edaa772e1687cc0e76859e6a373a80/docs/content/docs/en/operations/outbounds-routing.mdx)


## Автоматическое обнаружение локальной 3x-ui

Для Linux добавлена команда первичной настройки без ручного ввода URL панели:

```bash
routeweaver setup-3xui
```

Команда выполняет только read-only обнаружение и диагностику:

- находит исполняемый файл из `x-ui.service` через systemd, не предполагая фиксированный каталог установки;
- вызывает штатную команду `x-ui setting -show` и извлекает только порт и `webBasePath` в памяти;
- не выводит и не сохраняет полный вывод настроек, поскольку он может содержать секреты;
- получает MainPID службы и проверяет через `ss -ltnp`, что настроенный порт слушает именно процесс x-ui и только loopback-адрес;
- отказывается продолжать при wildcard/LAN/public bind, неизвестном владельце сокета, отсутствии systemd/iproute2 или неоднозначных настройках;
- строит локальный URL `http://127.0.0.1:<port>/<webBasePath>/` и читает Xray template через уже существующий защищённый API-клиент;
- выводит только безопасные счётчики и диагностические коды. Сам путь панели и полный Xray config не печатаются.

API token берётся из `ROUTEWEAVER_3XUI_TOKEN`; если переменная не задана и команда запущена в интерактивном терминале, токен запрашивается со скрытым вводом. Передавать token аргументом команды нельзя. Параметр `--auto` поддерживается также командами `inspect-3xui`, `diagnose-3xui`, `plan-3xui`, `route-test-3xui` и `apply-3xui`; он повторно обнаруживает локальную панель, поэтому пользователю не нужно копировать её URL или webBasePath. Для удалённой панели по-прежнему можно передать явный HTTPS URL.

**Граница безопасности:** команда не вызывает API update, не меняет 3x-ui, Xray, VPN, DNS, firewall, systemd unit или сетевые настройки. Она не включает feeds и не выполняет Apply. На не-Linux системах локальное обнаружение пока явно не поддерживается.

## Реализованный первый этап: read-only inspection

В RouteWeaver добавлен пакет `internal/threexui` и команда:

```bash
# API token is requested with hidden input; for automation use a protected environment variable.
routeweaver inspect-3xui --auto
# Для панели, слушающей только loopback на этом же сервере:
routeweaver inspect-3xui http://127.0.0.1:13852/<panel-path>
```

Команда:
- требует HTTPS для удалённых адресов; HTTP разрешает только для loopback (`localhost`, `127.0.0.1`, `::1`) и использует Bearer token из переменной окружения `ROUTEWEAVER_3XUI_TOKEN`;
- обращается только к `POST /panel/api/xray/` для чтения текущего template;
- запрещает HTTP redirects, ограничивает ответ 4 MiB и имеет сетевой timeout;
- проверяет API envelope, JSON template, outbound tags и структуру routing;
- выводит только число inbounds, outbound tags и количество существующих routing rules;
- не выводит и не сохраняет полный Xray config, token или значения конфигурации;
- не вызывает API write endpoint и не перезапускает Xray.

Пример результата:

```text
OK: connected to 3x-ui. Inbounds: 2; outbounds: 3; existing routing rules: 5
Outbound tags: direct, blocked, proxy
```

Это read-only reconnaissance, а не применение политики. Следующий этап — локальный preview с сохранением системного API-rule и явным отказом при любых других правилах; затем guarded backup/apply/health-check/rollback.


## Второй этап: локальный routing preview

Добавлена функция `BuildRoutingPreview` и команда:

```bash
# API token is requested with hidden input; for automation use a protected environment variable.
routeweaver plan-3xui --auto /var/lib/routeweaver ./protected/routeweaver-preview.json
```

Команда повторно читает текущий template панели, проверяет локальный bundle через aggregate.VerifyLatest, извлекает routing fragment из его content-addressed release directory и формирует полный локальный Xray config для предварительной проверки.

Защитные условия:

- существующее единственное системное API-rule 3x-ui сохраняется первым; отсутствие этого правила или любые дополнительные/пользовательские routing rules приводят к отказу;
- все outboundTag в новых правилах проверяются по фактическим outbounds панели;
- остальные поля верхнего уровня и неизвестные поля внутри routing сохраняются;
- preview создаётся только новым файлом, существующий файл не перезаписывается;
- файл создаётся с правами 0600 там, где ОС поддерживает POSIX permissions;
- команда не вызывает API update endpoint и не перезапускает Xray.

**Внимание:** preview содержит полный Xray config и потенциально чувствительные данные клиентов. На Linux сохраняйте его в каталоге с ограниченным доступом. На Windows ACL файла наследуется от родительского каталога — используйте каталог с заранее ограниченными ACL. Не прикладывайте preview к issue, PR или публичным artifacts.

Следующий этап после read-only preview — offline-валидация тем же Xray binary; guarded apply описан в четвёртом этапе ниже.


## Третий этап: offline validation полного preview через Xray-core

Добавлена команда:

```bash
routeweaver validate-3xui-preview /var/lib/routeweaver ./protected/routeweaver-preview.json /usr/local/bin/xray
```

Команда:
- проверяет целостность последнего локального routing-data bundle;
- читает полный preview как JSON object и ограничивает размер файла 32 MiB;
- использует GeoSite/GeoIP только из проверенного content-addressed release;
- запускает переданный Xray binary с `run -test -config` и временным `XRAY_LOCATION_ASSET`;
- ограничивает выполнение 30 секундами;
- не изменяет preview и файлы bundle, не создаёт staging и не вызывает API 3x-ui;
- подавляет stdout/stderr Xray, поскольку диагностический вывод может содержать значения из полного конфига и секреты клиентов.

Пример последовательности:

```bash
routeweaver plan-3xui https://panel.example.com/<panel-path> /var/lib/routeweaver ./protected/routeweaver-preview.json
routeweaver validate-3xui-preview /var/lib/routeweaver ./protected/routeweaver-preview.json /usr/local/bin/xray
```

Используйте Xray binary той же версии, что и на целевой панели. Успешная проверка означает, что Xray принимает синтаксис и структуру конфига с доступными GeoData; она **не** доказывает runtime-доступность outbounds, DNS upstream, сетевых маршрутов или успешный запуск production Xray в конкретной панели.

CI проверяет команду на закреплённом Xray-core v26.11.9 в full, IP-only и domain-only сценариях. Тесты также проверяют, что preview не изменяется и ошибки Xray не раскрывают содержимое stderr. Сама команда `validate-3xui-preview` остаётся read-only; отдельная команда `apply-3xui --confirm` описана в следующем разделе.


## Четвёртый этап: guarded apply с backup и проверяемым rollback

Добавлена команда явного применения:

```bash
# API token is requested with hidden input; for automation use a protected environment variable.
routeweaver apply-3xui --confirm \
  https://panel.example.com/<panel-path> \
  /var/lib/routeweaver \
  ./protected/routeweaver-preview.json \
  /usr/local/bin/xray \
  ./protected/backup-before-routeweaver.json
```

Команда требует явный флаг `--confirm`. До сетевой записи она:
1. проверяет routing-data bundle, заново строит ожидаемый preview из текущего panel template и bundle, сравнивает его с сохранённым файлом, затем проверяет те же байты через переданный Xray binary;
2. читает текущий template и проверяет, что preview основан именно на нём;
3. разрешает менять только `routing.rules` и `routing.domainStrategy`; любые изменения inbounds, outbounds, DNS и других полей приводят к отказу;
4. сохраняет единственное известное системное API-rule и отказывается от применения при любых дополнительных пользовательских/неизвестных routing rules;
5. проверяет, что каждый `outboundTag` существует;
6. читает состояние Xray — допускаются только `running` или `stop`;
7. сохраняет полный исходный template и `outboundTestUrl` в новый backup JSON, не перезаписывая существующий файл. На POSIX файл создаётся с правами `0600`; Windows ACL наследуется от каталога.

После этого адаптер:
- повторно читает панель перед записью, чтобы обнаружить изменения администратора после создания backup;
- отправляет полный template через документированный `POST /panel/api/xray/update`;
- повторно читает template и сравнивает его семантически;
- проверяет, что Xray сохранил исходное состояние `running`/ `stop`;
- при ошибке API, неопределённом результате, несовпадении read-back или плохом runtime state пытается вернуть исходный template;
- подтверждает rollback только после повторного чтения исходного template и проверки runtime state.

**Ограничения и риски:**
- 3x-ui API не предоставляет compare-and-swap, поэтому гонку с параллельным сохранением настроек другим администратором полностью исключить нельзя. Повторное чтение сужает это окно, но не закрывает его.
- Runtime health check проверяет сохранённый template и состояние процесса Xray. Он не подтверждает доступность VPN outbound, корректность DNS upstream, отсутствие утечек или успешный реальный трафик.
- Если запрос оборвался после сохранения, адаптер трактует результат как неопределённый и выбирает fail-closed: пытается вернуть исходный template, а не объявляет операцию успешной.
- Если автоматический rollback не удалось подтвердить, backup остаётся на диске; его нужно сохранить и восстановить вручную через UI 3x-ui. Не удаляйте его.
- Backup и preview содержат UUID, ключи и другие секреты. Храните их в защищённом каталоге, не отправляйте в issue/PR и не прикладывайте к CI artifacts.
- Проверка Xray binary должна использовать версию, совпадающую с целевой панелью. Mock API tests покрывают ошибки транзакции; real-panel E2E проверяет успешный apply, намеренный route mismatch, rollback и повторное сравнение активных route decisions на одной закреплённой версии.

Команда экспериментальная. Не используйте её на production-панели до тестирования на отдельной 3x-ui с той же версией. Текущая реализация не даёт обещания безотказного rollback при сетевой изоляции панели, сбое процесса или параллельных изменениях.


### Совместимость со стандартным шаблоном 3x-ui

В проверенном `internal/web/service/config.json` на commit `03f9c1da16edaa772e1687cc0e76859e6a373a80` стандартный шаблон содержит не только внутреннее API-rule, но и routing rule `geoip:private` → `blocked`, правило для BitTorrent, а также `direct` outbound с `settings.finalRules`, блокирующим `geoip:private`. Такой шаблон RouteWeaver намеренно отклоняет: `private` в политике RouteWeaver должен идти DIRECT, а outbound-level block не позволит выполнить это обещание даже при перестановке routing rules.

Для применения политики администратору сначала потребуется осознанно согласовать и изменить эти стандартные защитные настройки в самой панели. RouteWeaver не удаляет их автоматически и не меняет `outbounds`/`finalRules`. До такого согласования `plan-3xui`/`apply-3xui` должны завершаться безопасным отказом. Это важное ограничение совместимости, а не ошибка, которую следует обходить.


Также адаптер отказывается от DNS outbound, в котором `settings.rules[].qType` содержит числовой `0`: проверенный `SaveXraySetting` 3x-ui переписывает такое значение в строку при сохранении. Это изменение нарушило бы точный read-after-write и могло бы помешать восстановлению исходного template. До отдельной реализации обратимого нормализатора такие шаблоны не применяются.


## Read-only compatibility diagnostics

Добавлена команда:

```bash
# API token is requested with hidden input; for automation use a protected environment variable.
routeweaver diagnose-3xui https://panel.example.com/<panel-path>
# Для локальной панели на том же сервере:
routeweaver diagnose-3xui http://127.0.0.1:13852/<panel-path>
```

Команда получает текущий template через read-only API и выводит все обнаруженные блокеры за один проход. Проверяются:

- отсутствие, дублирование или неправильная позиция внутреннего API-rule 3x-ui;
- дополнительные/неуправляемые routing rules;
- отсутствующие и повторяющиеся outbound tags;
- `settings.finalRules`, блокирующие `geoip:private` и конфликтующие с контрактом `private → DIRECT`;
- числовой `qType: 0` в DNS outbound, который закреплённый save path панели переписывает;
- некорректная структура routing/outbounds, если она доступна для анализа.

Диагностика не выводит полный Xray config, клиентские UUID, credentials или значения настроек и не вызывает endpoint записи. Найденные несовместимости выводятся как `BLOCKER` с кодом и безопасным пояснением. Код возврата 0 означает только, что перечисленные проверки не нашли известных блокеров; это не подтверждает совместимость неизвестных расширений, runtime traffic или production readiness.

Если API envelope, JSON или структура outbounds настолько повреждены, что клиент не может безопасно разобрать template, команда завершится с общей ошибкой чтения. Для структурно корректного template, но с пустыми/повторяющимися tags, read-only client сохраняет значения для диагностики; `plan-3xui` и `apply-3xui` по-прежнему отклоняют такие конфигурации.

Пример ожидаемого применения:

1. Запустить `diagnose-3xui` и сохранить коды блокеров.
2. Вручную согласовать каждое правило/настройку в самой панели или в контролируемой тестовой копии.
3. Повторить диагностику.
4. Только после отсутствия известных блокеров сформировать preview и отдельно проверить его через Xray.
5. Не считать успешную диагностику заменой изолированного real-panel E2E.

Команда намеренно не предлагает автоматический режим миграции stock 3x-ui template: удаление `geoip:private` или BitTorrent rules без явного решения администратора может ослабить защиту и изменить существующую маршрутизацию.


См. также: [процедура ручной миграции и согласования stock template](three-x-ui-migration.md). Автоматическая миграция и merge дополнительных правил в v1 не поддерживаются.


## Проверка реально работающего routing table

В закреплённом 3x-ui commit `03f9c1d` endpoint `POST /panel/api/xray/routeTest` вызывает `XrayService.TestRoute`, который обращается к активному Xray RoutingService через gRPC. Это позволяет проверить не только сохранённый template, но и фактическое решение работающего router.

RouteWeaver предоставляет read-only метод `Client.TestRoute` и CLI:

```bash
# API token is requested with hidden input; for automation use a protected environment variable.
routeweaver route-test-3xui https://panel.example.com/<panel-path> domain blocked.example vpn-exit tcp 443
routeweaver route-test-3xui https://panel.example.com/<panel-path> ip 203.0.113.10 direct udp 443
```

Команда:
- читает текущий template, чтобы определить default outbound (первый outbound);
- спрашивает live router о маршруте домена или IP;
- сравнивает фактический outbound с ожидаемым;
- поддерживает TCP/UDP и порт;
- не отправляет трафик на указанный destination и не изменяет настройки панели.

Если ни одно правило не совпало, API возвращает `matched=false`; RouteWeaver трактует это как первый outbound по умолчанию. При совпадении правила команда сверяет фактический `outboundTag`. Ошибки API не выводят серверные сообщения, чтобы не раскрыть внутренние детали панели.

**Важно:** `routeTest` подтверждает выбор outbound активным routing table, но не доказывает, что выбранный outbound способен установить соединение или что внешний IP/DNS/QUIC фактически соответствует ожиданиям. Для production E2E отдельно нужны контролируемые тестовые outbounds и наблюдение реального трафика.

## Уточнение hot-apply в закреплённой версии

Контроллер `updateSetting` вызывает `RestartXray(false)`, но это не означает обязательный перезапуск процесса. В закреплённой реализации `XrayService.RestartXray` сначала пытается применить поддерживаемые изменения через Xray gRPC API (hot-apply); полный restart используется, если hot-apply невозможен или запрошен принудительно. Поэтому одного HTTP success, неизменного PID или статуса `running` недостаточно для проверки новых routing rules.

Проверка активного решения через `routeTest` встроена в guarded Apply через опциональный route-checks файл. До backup/write RouteWeaver снимает baseline текущих решений активного Xray для всех destinations. После записи и read-after-write он проверяет ожидаемые outbounds. При ошибке или несовпадении выполняется rollback; затем RouteWeaver проверяет исходный template, runtime state и каждый routeTest result против baseline. Если восстановление маршрутов не подтверждено, операция возвращает ошибку и сохраняет backup. Отдельная CLI-команда `route-test-3xui` остаётся доступной для диагностики.


## Результат изолированного real-panel E2E

**Run #19 — success**

Workflow [3x-ui isolated E2E](https://github.com/ZelleoO/RouteWeaver/actions/runs/48316224916) собрал настоящий 3x-ui 3.12.0 из закреплённого commit 03f9c1da16edaa772e1687cc0e76859e6a373a80, запустил его с отдельной SQLite БД, временным TLS-сертификатом и API token, затем применил RouteWeaver preview к disposable panel. Xray-core 26.11.9 был загружен с проверкой SHA-256.

Подтверждено на реальной панели:
- чтение Xray template через фактический controller response envelope (внешний obj — JSON string, внутренний xraySetting — JSON RawMessage);
- read-only planning, offline Xray validation, guarded apply-3xui --confirm, сохранение и read-after-write;
- вызов реального POST /panel/api/xray/routeTest, который обращается к активному Xray RoutingService через gRPC;
- 13 live route assertions на активном Xray Router: домены, IPv4, IPv6, UDP/443 и DIRECT default;
- проверены пересечения приоритетов: BLOCK выше Force VPN/Force Direct/geoblock и private; private выше Force VPN/geoblock; Force VPN выше Force Direct/geoblock; Force Direct выше geoblock;
- Xray оставался в состоянии running после применения.

Тестовый harness намеренно вручную приводит только disposable panel к совместимому шаблону: сохраняет API rule, удаляет конфликтующие stock routing/finalRules и добавляет изолированные test outbounds. vpn-out и block-out в E2E являются blackhole placeholders; routeTest проверяет только выбор outbound и не отправляет трафик. Это не автоматическая миграция stock template и не проверка реального внешнего IP, DNS, QUIC или пропускной способности.

Первый запуск E2E выявил ошибку фикстур: домены в зоне .example правильно попадали под системное private → DIRECT. Тестовые домены заменены на .example.net; сама routing policy не менялась. Run #19 после расширения fixtures с перекрывающимися категориями и IPv6 завершился success. Затем Run #51 (https://github.com/ZelleoO/RouteWeaver/actions/runs/48318163394) прошёл с передачей route-checks файла непосредственно в apply-3xui: все 13 assertions были выполнены внутри guarded transaction до возврата успеха; отдельная CLI-проверка повторила все 13 маршрутов. Run #52 (https://github.com/ZelleoO/RouteWeaver/actions/runs/48319553213) проверил негативный путь: намеренно неверный outbound вызвал отказ Apply и rollback; после него template, состояние running и routeTest baseline совпали с состоянием до применения. После negative test тот же E2E успешно выполнил обычный apply и все 13 route assertions. Run #54 (https://github.com/ZelleoO/RouteWeaver/actions/runs/48321154506) дополнительно подтвердил, что сам Apply снимает route baseline до backup/write и проверяет его внутри rollback: все исходные решения активного Xray совпали после восстановления.

Что ещё не подтверждено:
- матрица нескольких версий 3x-ui/Xray и целевых ОС;
- реальный DIRECT/VPN traffic, внешние IP и DNS/DoQ/QUIC;
- compare-and-swap против конкурентного изменения панели.

E2E подтверждает успешный и rollback-пути, включая внутреннюю проверку route baseline, на одной закреплённой версии API/Xray, но не делает адаптер production-ready.


## Route assertions внутри guarded apply

Для проверки активной маршрутизации непосредственно в транзакции можно передать файл проверок последним аргументом:

```bash
routeweaver apply-3xui --confirm https://panel.example.com/<panel-path> ./data ./preview.json ./xray ./backup.json ./config/route-checks.example.json
```

Формат файла показан в config/route-checks.example.json. Корневое поле checks содержит до 128 проверок. Каждая проверка задаёт ровно одно поле domain или ip, ожидаемый expectedOutboundTag, а также необязательные inboundTag/protocol и network/port (по умолчанию tcp/443).

До backup и API write RouteWeaver проверяет структуру файла, отсутствие неизвестных JSON-полей, размер не более 1 MiB, корректность destination и наличие каждого ожидаемого outbound tag в preview, затем снимает активный route baseline для тех же destinations. Route assertions требуют, чтобы Xray уже был running: если процесс остановлен, операция отклоняется до backup/write. Run #51 подтвердил успешный путь на реальной панели с полным набором из 13 проверок.

После API write, read-after-write и runtime state check RouteWeaver вызывает реальный 3x-ui routeTest для каждого destination. Успех требует explicit rule match и точного совпадения outbound tag. API error, отсутствие совпавшего правила или другой outbound запускают тот же rollback, что и ошибка read-after-write/runtime health. После rollback активные решения повторно запрашиваются и сравниваются с pre-apply baseline. Без route-checks файла сохраняется прежнее поведение — template/readback/runtime проверки без активных route assertions.

Если Apply запущен с непустым route-checks файлом, rollback дополнительно сверяет активные route decisions с baseline, снятым до backup/write: после восстановления template и runtime state вызывается `VerifyRouteBaseline`. Если route-checks не передан, rollback проверяет template и runtime state без сравнения route baseline. RouteTest не устанавливает соединение с destination и не подтверждает внешний IP/DNS/QUIC.


## DNS policy support in the current adapter

The guarded 3x-ui preview/apply currently rejects any generated DNS object. This is intentional fail-closed behavior: the adapter only owns the agreed routing fields and cannot yet preserve, compare and verify the panel's DNS object safely. It must not silently drop a DNS block produced by RouteWeaver. The isolated 3x-ui E2E uses a DNS-free fixture; a separate unit test asserts that DNS-enabled previews are rejected. For DNS policy, use standard Xray prepare/activation or configure DNS manually in the panel. Do not treat 3x-ui apply as applying RouteWeaver DNS policy.

## Custom GeoData: обязательная подготовка перед apply

Xray routing теперь использует отдельные content-addressed ресурсы `ext:geosite_routeweaver_<hash>.dat:ROUTEWEAVER_*` и `ext:geoip_routeweaver_<hash>.dat:ROUTEWEAVER_*`. Bundle сохраняет исходные `geosite.dat` / `geoip.dat`, но они не копируются поверх штатных файлов Xray. Новые файлы устанавливаются под версионными именами; это позволяет оставить предыдущую GeoData доступной для rollback.

`apply-3xui --confirm` выполняет следующий preflight до любого panel config write:
1. Проверяет release manifest, SHA-256 и content-derived alias каждого ресурса.
2. Устанавливает недостающие файлы в каталог Xray resources атомарно и без overwrite. Если файл с таким именем уже существует с другим содержимым, команда останавливается.
3. Запрашивает `GET /panel/api/xray/geodata/files` и требует, чтобы запущенная панель видела все необходимые файлы.
4. Передаёт GeoSite и GeoIP selectors в `POST /panel/api/xray/geodata/validate`; неизвестный файл или категория блокирует apply.
5. Только после успешной проверки выполняет существующий guarded template backup/apply/read-after-write/runtime/route assertions.

**Команда запускается на самом сервере 3x-ui.** Установка ресурсов выполняется локально в файловую систему, API панели используется для подтверждения того, что процесс 3x-ui читает именно этот каталог. Если RouteWeaver запустить на другой машине, локальная установка не попадёт на сервер панели и API validation должна отказать.

Asset directory для `apply-3xui` разрешается в следующем порядке: явные переменные текущего процесса (`ROUTEWEAVER_XRAY_ASSET_DIR`, `XRAY_LOCATION_ASSET`, `xray.location.asset`, `XUI_BIN_FOLDER`); затем те же известные ключи из `Environment` выбранной systemd-службы `x-ui.service`; затем каталог рядом с переданным Xray binary. Значение из systemd читается в памяти с лимитом 64 KiB, stderr и остальные переменные не выводятся. Путь должен быть абсолютным, нормализованным, существующим реальным каталогом; symlink отклоняется. Если systemd environment не содержит asset path, fallback на каталог Xray binary всё равно не считается доказательством правильности: обязательна успешная проверка через panel API, что запущенная панель видит каждый файл и категорию. Для production запусков не задавайте override наугад.

При неуспехе до изменения template новые файлы могут остаться как неиспользуемые immutable assets; текущий config не затрагивается. Если guarded apply после этого откатывается, предыдущие alias-файлы не удаляются. Автоматический garbage collection отложен до отдельного доказательства, что текущий template и все резервные конфигурации больше не ссылаются на alias.

### DNS в первом локальном VPN запуске

RouteWeaver DNS policy пока намеренно не включается в 3x-ui preview/apply: адаптер безопасно отказывается от generated DNS object, вместо того чтобы молча потерять или перезаписать DNS настройки панели. Для первого RU ENTRY → FI EXIT запуска оставьте `dns:` отсутствующим в локальном policy и сохраните существующую DNS-конфигурацию панели/AdGuard Home. Поддержку безопасного merge DNS settings нужно реализовать и проверить отдельно; это не блокирует тест маршрутизации с уже работающим DNS.

If the systemd unit declares any `EnvironmentFiles`, discovery now stops safely rather than falling back to the Xray executable directory and potentially selecting the wrong resource directory. The current implementation reads the `Environment` and `EnvironmentFiles` properties with a 64 KiB output bound, keeps values in memory, and never logs unrelated variables or secrets. Environment-file parsing is intentionally deferred until supported syntax, path resolution and file trust can be validated; an operator may use an explicit asset-directory override only after independently verifying the service configuration. The 3x-ui GeoData API validation remains mandatory before template write.
