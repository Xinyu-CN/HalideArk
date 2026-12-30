#!/bin/sh
set -eu

TARGET_URL="${BACKEND_INTERNAL_URL:-http://backend:8080}"
TARGET_URL="${TARGET_URL%/}"
SENTINEL="http://__HALIDEARK_BACKEND_INTERNAL_URL__"

for f in .next/routes-manifest.json .next/required-server-files.json server.js; do
  if [ -f "$f" ]; then
    sed -i "s|${SENTINEL}|${TARGET_URL}|g" "$f"
  fi
done

exec node server.js
