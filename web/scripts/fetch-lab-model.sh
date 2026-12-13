#!/usr/bin/env bash
# Downloads vosk-model-small-ru and repacks it as .tar.gz (the format
# vosk-browser expects) into web/.lab-models/, which is gitignored. Used only by
# the F0-1 prototype page; the model is never committed or built into the app.
set -euo pipefail

cd "$(dirname "$0")/.."
NAME=vosk-model-small-ru-0.22
URL="https://alphacephei.com/vosk/models/${NAME}.zip"
OUT=.lab-models/vosk-model-small-ru.tar.gz

mkdir -p .lab-models
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fL --progress-bar -o "$tmp/model.zip" "$URL"
unzip -q "$tmp/model.zip" -d "$tmp"
tar -C "$tmp" -czf "$OUT" "$NAME"
ls -l "$OUT"
