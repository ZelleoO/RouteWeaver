#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

echo "== Routing-data Release publisher contract =="
python3 -m unittest scripts.test_publish_routing_data_release -v

echo
echo "== Routing-data builder and downloader lifecycle =="
go test ./internal/aggregate ./internal/releasefeed -count=1 -v

echo
echo "PASS: synthetic routing-data Release lifecycle checks completed"
