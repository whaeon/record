#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
exec .venv/bin/uvicorn app.main:app --host "${DATASOURCE_HOST:-0.0.0.0}" --port "${DATASOURCE_PORT:-8090}"
