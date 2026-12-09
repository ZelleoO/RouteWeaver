# Безопасное развёртывание Xray

Этот документ описывает безопасную подготовку и применение артефактов RouteWeaver. `prepare-xray` остаётся офлайн-операцией. Для обычной установки Xray добавлен guarded activation на Linux с systemd: он переключает полный каталог config+GeoData, управляет службой и при ошибке пытается вернуть предыдущий каталог. На Windows и системах без systemd автоматическое управление обычным Xray пока не поддерживается.

## Модель безопасности

Развёртывание разделено на четыре независимых действия:

1. **Сборка** — RouteWeaver создаёт неизменяемый release bundle.
2. **Проверка** — `routeweaver verify` проверяет latest pointer, manifest, SHA-256 и целостность файлов.
3. **Подготовка** — `routeweaver prepare-xray` формирует отдельный каталог с итоговым `config.json` и GeoData, затем запускает Xray `run -test`.
4. **Применение** — `routeweaver activate-xray --confirm` на Linux останавливает systemd unit, переименовывает текущий каталог в backup, переводит staging в активный каталог, запускает службу и проверяет её состояние. При передаче `traffic-checks.json` после запуска выполняются реальные HTTPS-проверки через локальный Xray SOCKS5 inbound; только после их успеха транзакция фиксируется. Ошибка проверки запускает автоматический rollback. Журнал транзакции позволяет восстановить незавершённое переключение командой `recover-xray`.

Нельзя пропускать этапы проверки или заменять их простым копированием файлов.

## Проверка реального HTTPS-трафика при активации

`activate-xray` может принять необязательный JSON-файл с проверками. Файл должен находиться локально на сервере и не должен попадать в публичный репозиторий. SOCKS5 адрес ограничен loopback (`127.0.0.1`, `::1` или `localhost`); публичные proxy адреса запрещены.

Пример `traffic-checks.json`:

```json
{
  "socks_address": "127.0.0.1:10808",
  "probes": [
    {
      "url": "https://health.example.net/routeweaver",
      "expected_status": 200,
      "expected_body_contains": "routeweaver-ok",
      "timeout_seconds": 10
    },
    {
      "url": "https://egress.example.net/check",
      "expected_status": 200,
      "expected_body_contains": "203.0.113.25",
      "timeout_seconds": 10
    }
  ]
}
```

`expected_body_contains` должен быть маркером, который действительно возвращает ваш контролируемый endpoint. Во втором примере это может быть ожидаемый публичный egress IP. Не используйте фиктивный адрес из примера в production.

Активация с проверками:

```bash
sudo routeweaver activate-xray --confirm \\
  /var/lib/routeweaver-xray/current \\
  /var/lib/routeweaver-xray/stage \\
  /var/lib/routeweaver-xray/backup-2026-12-09 \\
  /usr/local/bin/xray xray.service \\
  /etc/routeweaver/traffic-checks.json
```

Каждый probe выполняет HTTPS GET через SOCKS5 CONNECT. TLS-сертификат проверяется системным trust store, редиректы не выполняются, ответ ограничен 1 MiB. При неуспехе любой проверки RouteWeaver до фиксации транзакции восстанавливает прежний каталог. Вручную повторить одну проверку можно командой `routeweaver probe-xray <loopback-socks5-address> <https-url> <expected-http-status> <expected-body-marker>`.

Эти probes подтверждают фактическое установление соединения, TLS и получение ожидаемого HTTP-ответа через активный Xray. Они не заменяют проверки QUIC/UDP, DNS leak, IPv6 reachability или независимого подтверждения внешнего IP, если endpoint не возвращает такой проверяемый маркер.


## До начала работ

- Убедитесь, что у вас есть независимый доступ к серверу (например, консоль провайдера), если SSH или VPN перестанут работать.
- Зафиксируйте текущую версию Xray-core и способ запуска службы.
- Найдите фактические пути активного конфига и GeoData, а также пользователя службы.
- Убедитесь, что подготовленные outbound tags соответствуют реальным тегам Xray-конфигурации.
- Проверьте свободное место для резервной копии и нового комплекта.
- Не помещайте UUID, REALITY private keys, пароли, токены, SSH-ключи и другие секреты в публичный репозиторий или отчёты CI.

## Подготовка без изменения работающей конфигурации

Сначала соберите и проверьте release:

```bash
routeweaver build
routeweaver verify
```

Подготовьте конфигурацию по пути, который ещё не существует. RouteWeaver соберёт комплект во временном соседнем каталоге и атомарно опубликует его после успешного `xray run -test`. Каталог staging создаётся с правами `0700`, а содержащий секреты `config.json` — `0600`; это исключает групповое и общедоступное чтение на POSIX-системах. На Windows фактическую защиту обеспечивает ACL каталога назначения — размещайте staging в каталоге с ограниченным доступом. Укажите существующий Xray config и бинарный файл именно той версии, которая будет работать на целевом сервере:

```bash
routeweaver prepare-xray ./data /etc/xray/config.json /usr/local/bin/xray /var/tmp/routeweaver-stage
```

Проверка release ограничивает размер `aggregation.json` до 256 MiB, Xray routing JSON до 64 MiB и каждого GeoData asset до 512 MiB; служебные JSON и `SHA256SUMS` имеют отдельные меньшие лимиты. Это предотвращает неограниченное чтение локально подменённых артефактов. Команда `prepare-xray` дополнительно ограничивает исходный Xray config и сгенерированный routing JSON 32 MiB, а каждый GeoData asset — 512 MiB; release pointer проверяется на точный content-addressed путь `releases/<sha256>`. GeoData копируется в staging потоково с повторной проверкой типа файла и размера: большие `geosite.dat`/`geoip.dat` не загружаются целиком в оперативную память. Команда должна завершиться сообщением об успешной проверке. Вывод Xray при проверке намеренно скрывается: полный конфиг может содержать UUID, пароли, private keys и другие секреты. При ошибке CLI сообщает только факт отказа валидатора, не раскрывая его stdout/stderr. В staging-каталоге должны находиться:

- `config.json` — объединённая конфигурация;
- `assets/geosite.dat`;
- `assets/geoip.dat`.

Проверьте комплект повторно тем же Xray binary:

```bash
XRAY_LOCATION_ASSET=/var/tmp/routeweaver-stage/assets \
  /usr/local/bin/xray run -test -config /var/tmp/routeweaver-stage/config.json
```

До завершения этой проверки не переключайте работающий сервис на новый комплект.

## Резервное копирование перед применением

Автоматический backup, создаваемый `activate-xray`, сохраняет только управляемый каталог `current/` (config+GeoData). До первого production-применения отдельно сохраните systemd unit, бинарный файл Xray и связанные внешние файлы/сертификаты: activation их не изменяет и не архивирует. Эта дополнительная копия должна находиться вне переключаемого каталога.\n\nРезервная копия должна включать **весь активный комплект**, а не только JSON:

- текущий Xray config;
- используемые `geosite.dat` и `geoip.dat`;
- дополнительные файлы конфигурации, если используются include/fragment-механизмы;
- сведения о владельце, группе и правах файлов;
- текущую версию Xray binary/package и параметры systemd unit.

Создайте каталог резервной копии с меткой времени, ограничьте доступ (например, `0700`) и убедитесь, что файлы действительно скопированы. Зафиксируйте SHA-256 резервных файлов. Храните резервную копию вне каталога, который будет заменяться при переключении.

**Не перезаписывайте активные файлы по одному.** Подготовьте новый комплект в отдельном каталоге на той же файловой системе, проверьте его и переключайте согласованно. Если ваша схема установки не поддерживает атомарное переключение каталога/символической ссылки, заранее подготовьте проверенную последовательность копирования и отката.

## Применение обычного Xray на Linux/systemd

Перед первым использованием подготовьте отдельный управляемый каталог. Активный каталог, staging и backup должны быть соседними каталогами на одной файловой системе. Родительский каталог, каталоги комплектов, config и GeoData не должны иметь group/world write permissions; activation откажется работать с небезопасными правами. На Linux они, а также переданный Xray binary и его родительский каталог, должны принадлежать пользователю, запускающему RouteWeaver (в рекомендуемой схеме — root); binary и его каталог также не должны быть доступны на запись группе или всем пользователям. Systemd unit должен запускать Xray с конфигурацией `<active-dir>/config.json` и переменной `XRAY_LOCATION_ASSET=<active-dir>/assets`. Текущая версия activation требует, чтобы Xray service имел доступ к закрытому staging-каталогу; сейчас это означает запуск RouteWeaver и Xray service от одного привилегированного пользователя (обычно root). Поддержка отдельного service user/group будет добавлена отдельно.

Пример структуры (пути условные):

```text
/var/lib/routeweaver-xray/
  current/             # активный каталог, уже используемый systemd unit
  stage-2026-12-09/    # создан командой prepare-xray
  backup-2026-12-08/   # новый путь для предыдущего комплекта
```

Перед первым включением RouteWeaver выполните однократное подключение (bootstrap): создайте `current/` и `current/assets/`, скопируйте туда текущий рабочий Xray config и именно те GeoData assets, на которые он ссылается. Сохраните исходные файлы в прежнем месте как дополнительную страховочную копию. Проверьте копию командой Xray `run -test` с `XRAY_LOCATION_ASSET=<current>/assets`. Только после успешной проверки измените существующий systemd unit на стабильные пути `current/config.json` и `current/assets`, перезапустите службу и убедитесь, что она работает. Не выполняйте bootstrap наугад: если конфигурация использует include-файлы, сертификаты или другие внешние ресурсы, они должны оставаться доступными по исходным путям либо быть отдельно перенесены и проверены.

Пример ключевых строк systemd unit (адаптируйте существующий unit, не заменяйте его вслепую — сохраните нужные capabilities, sandboxing и ограничения):

```ini
[Service]
User=root
ExecStart=/usr/local/bin/xray run -config /var/lib/routeweaver-xray/current/config.json
Environment=XRAY_LOCATION_ASSET=/var/lib/routeweaver-xray/current/assets
Restart=on-failure
```

Если ваш unit использует отдельного пользователя, текущая версия RouteWeaver не сможет предоставить ему доступ к закрытому staging-каталогу автоматически. Не ослабляйте права до публичного чтения; дождитесь реализации управляемых owner/group permissions.

Подготовьте staging, затем проверьте его Xray binary. Для активации используйте **новое, ещё не существующее имя backup-каталога**:

```bash
routeweaver prepare-xray /var/lib/routeweaver-data \
  /etc/xray/config.json /usr/local/bin/xray \
  /var/lib/routeweaver-xray/stage-2026-12-09

sudo routeweaver activate-xray --confirm \
  /var/lib/routeweaver-xray/current \
  /var/lib/routeweaver-xray/stage-2026-12-09 \
  /var/lib/routeweaver-xray/backup-2026-12-08 \
  /usr/local/bin/xray xray.service
```

Activation проверяет структуру обоих каталогов, запрещает существующий backup, через `systemctl show` убеждается, что `ExecStart` использует именно тот Xray binary, которым проверяется staging, указывает на `current/config.json`, а `Environment` содержит точный `XRAY_LOCATION_ASSET=current/assets`, повторно запускает переданным Xray binary `run -test` для staging непосредственно перед остановкой службы, создаёт lock и transaction journal, останавливает службу, сохраняет старый каталог переименованием, переводит staging в активный путь, запускает systemd unit и проверяет `systemctl is-active`. Предыдущий каталог остаётся в backup и не удаляется автоматически. Переключение каталогов выполняется последовательными rename-операциями, а не одной общей атомарной операцией; журнал нужен для безопасного восстановления после прерывания процесса.

**Важно:** успешный `systemctl is-active` подтверждает только состояние службы, а не работоспособность маршрутизации или пользовательского трафика. После активации отдельно проверьте журналы, inbound, DNS, IPv4/IPv6, DIRECT/VPN/BLOCK и fail-closed при недоступности VPN. Не удаляйте backup до завершения этих проверок. Activation сохраняет config+GeoData; бинарный файл Xray и systemd unit она не заменяет и не архивирует.

### Восстановление прерванной транзакции

Если процесс RouteWeaver аварийно завершился, в родительском каталоге могут остаться `.routeweaver-activation.json` и `.routeweaver-activation.lock`. Сначала убедитесь, что другой процесс RouteWeaver не выполняет activation. Удалять stale lock можно только после этой проверки; затем выполните:

```bash
sudo rm /var/lib/routeweaver-xray/.routeweaver-activation.lock
sudo routeweaver recover-xray --confirm \
  /var/lib/routeweaver-xray /usr/local/bin/xray xray.service
```

Recovery повторно проверяет backup перед возвратом предыдущего каталога и запускает Xray `run -test` перед восстановлением. Если журнал фиксирует полностью завершённую транзакцию, новая версия сохраняется только при успешном старте и проверке состояния службы; иначе выполняется rollback. Не удаляйте journal или backup вручную, пока recovery не завершился успешно.

Если хотя бы одна пользовательская проверка трафика не проходит после успешной активации, используйте отдельную процедуру отката ниже; текущий автоматический health check не проверяет сетевой маршрут.

## Откат после успешной активации

Если systemd unit запустился, но последующие пользовательские проверки трафика не прошли, верните предыдущий полный комплект командой `rollback-xray`. Укажите текущий active directory, путь сохранённого backup и новое имя каталога, куда будет перемещён неудачный текущий комплект:

```bash
sudo routeweaver rollback-xray --confirm \
  /var/lib/routeweaver-xray/current \
  /var/lib/routeweaver-xray/backup-2026-12-08 \
  /var/lib/routeweaver-xray/failed-2026-12-09 \
  /usr/local/bin/xray xray.service
```

Команда повторно проверяет backup через переданный Xray binary, использует ту же транзакцию: останавливает службу, сохраняет текущий комплект в `failed-dir`, возвращает backup в active path, запускает службу и проверяет systemd active state. Никакие каталоги не удаляются автоматически. После rollback повторите тесты DNS, IPv4/IPv6, DIRECT/VPN/BLOCK и fail-closed. Если backup отсутствует или уже перемещён, команда безопасно откажется от переключения.

## Ограничения текущей автоматизации

- Обычный Xray activation поддерживает только Linux с systemd. Windows service management и другие init systems пока не поддерживаются.
- Activation управляет только каталогом config+GeoData. Он не меняет Xray binary, systemd unit, пользователя службы или дополнительные include-файлы.
- Service account должен иметь доступ к закрытому staging-каталогу; отдельная настройка владельца/группы пока не реализована.
- Systemd health check подтверждает active state. При наличии `traffic-checks.json` дополнительно проверяется реальный HTTPS/TCP обмен через SOCKS5 до фиксации activation; без такого файла остаётся только проверка состояния службы. DNS leak, QUIC handshake и IPv6 reachability пока требуют отдельных операторских/интеграционных проверок.
- После аварийного завершения может остаться stale lock. Его разрешено удалять только после проверки, что другой процесс RouteWeaver не работает.
- Переключение — две последовательные rename-операции с журналом восстановления, а не одна атомарная замена каталога.
- Для полноценного production deployment ещё требуются отдельные probes трафика, управление правами service user/group, compatibility tests для разных init systems и расширенная проверка восстановления после отказов.


## Отдельно: 3x-ui API deployment adapter

Для 3x-ui реализован экспериментальный guarded apply через `routeweaver apply-3xui --confirm`. Он сохраняет полный Xray template и outbound test URL в новый backup, проверяет preview через локальный Xray binary, проверяет неизменность текущего template перед записью, применяет полный template, затем выполняет read-after-write и проверку состояния Xray. При неопределённом ответе API или неуспешной проверке выполняется попытка rollback с подтверждением результата.

Это не заменяет описанную выше полную систему deployment для обычной установки Xray: адаптер 3x-ui не управляет файловым комплектом GeoData на сервере и не выполняет реальные сетевые проверки DIRECT/VPN/BLOCK. Статус процесса `running` сам по себе не доказывает, что пользовательский VPN-трафик работает.

API 3x-ui не имеет compare-and-swap для Xray template. Не запускайте несколько операций RouteWeaver и не сохраняйте настройки вручную в панели параллельно с apply. Backup может содержать клиентские секреты; храните его вне репозитория в защищённом каталоге. При статусе rollback unverified не удаляйте backup и восстановите предыдущий template через UI.


## Внешняя acceptance-проверка DNS, QUIC и egress

Для проверок, которые не выполняются локальным Xray harness или обычным systemd health check, используй [network acceptance matrix](network-acceptance.md) и scripts/network_acceptance.sh. Она требует активный TUN/transparent datapath и ожидаемые внешние IP; в обычном GitHub CI она не запускается. Не считай успешный routeTest или UDP/443 assertion доказательством реального QUIC handshake или отсутствия DNS leaks.
