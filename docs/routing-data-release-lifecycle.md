# Воспроизводимая проверка routing-data Release lifecycle

Этот набор проверяет контракт публикации и загрузки routing-data bundle без обращения к реальному production feed и без публикации настоящего GitHub Release.

## Запуск

Из корня репозитория:

```bash
./scripts/test_routing_data_release_lifecycle.sh
```

Скрипт выполняет две группы проверок:

1. Publisher: fake GitHub CLI проверяет последовательность draft → upload всех обязательных assets → publish → read-back verification, а также отказ при недостающих/небезопасных assets и при ошибке публикации.
2. Builder/downloader: aggregate tests проверяют versioned bundle, manifest, SHA256SUMS, provenance/license evidence, GeoData assets, content-addressed release directory и сохранение последнего успешного bundle. releasefeed tests проверяют выбор routing-data Release, asset allowlist, checksum/manifest verification, atomic latest pointer, повторное обновление и LKG при повреждённых/недоступных assets.

## Что тест не доказывает

- Он не публикует настоящий публичный Release и не использует production feeds.
- Он не подтверждает лицензии внешних источников.
- Он не проверяет внешнюю доступность DIRECT/VPN, DNS leaks или QUIC.
- SHA256SUMS из одного Release не аутентифицирует издателя.

Реальный production lifecycle остаётся отдельным acceptance gate: только после подтверждения redistribution rights нужно опубликовать bundle из разрешённых feeds, скачать его конечным CLI, выполнить verify, повторное обновление и негативный LKG recovery test.
