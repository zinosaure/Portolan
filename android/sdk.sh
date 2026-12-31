#!/bin/bash
# Installs the SDK packages missing from the volume. Usage: sdk.sh <package>...
set -euo pipefail
if [ ! -x /sdk/cmdline-tools/latest/bin/sdkmanager ]; then
    curl -fsSL https://dl.google.com/android/repository/commandlinetools-linux-13114758_latest.zip -o /tmp/t.zip
    mkdir -p /sdk/cmdline-tools && unzip -q /tmp/t.zip -d /tmp/t && mv /tmp/t/cmdline-tools /sdk/cmdline-tools/latest
fi
missing=()
for p in "$@"; do [ -d "/sdk/${p//;//}" ] || missing+=("$p"); done
[ ${#missing[@]} -eq 0 ] && exit 0
yes 2>/dev/null | sdkmanager --licenses >/dev/null || true
sdkmanager "${missing[@]}" >/dev/null
