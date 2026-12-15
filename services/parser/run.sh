#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
exec .venv/bin/uvicorn app.main:app --host "${PARSER_HOST:-0.0.0.0}" --port "${PARSER_PORT:-8091}"
