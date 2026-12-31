#!/bin/sh
# The first time, VS Code is given settings for a small screen. They are yours afterwards.
set -eu
mkdir -p /data/user/User "$HOME"

if [ ! -e /data/user/User/settings.json ]; then
    cat >/data/user/User/settings.json <<'EOF'
{
    "editor.minimap.enabled": false,
    "editor.unicodeHighlight.nonBasicASCII": false,
    "editor.wordWrap": "on",
    "telemetry.telemetryLevel": "off",
    "update.mode": "none",
    "window.menuBarVisibility": "compact",
    "window.menuStyle": "custom",
    "window.titleBarStyle": "native",
    "workbench.secondarySideBar.defaultVisibility": "hidden",
    "workbench.startupEditor": "none"
}
EOF
fi
# Its own sandbox needs rights that a container should not have: the container is the sandbox.
exec code --wait --new-window --skip-welcome --no-sandbox --disable-gpu --password-store=basic \
    --force-device-scale-factor="$APP_SCALE" --user-data-dir=/data/user --extensions-dir=/data/extensions "${APP_OPEN:-/files}"
