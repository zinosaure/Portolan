#!/bin/sh
# Begins an AppImage. It is unpacked once: they mount themselves otherwise, which a container may not do.
set -eu
chmod +x "$APP_PROGRAM" 2>/dev/null || true # one that was downloaded is not a program yet
unpacked=/data/unpacked/$APP_ID
version=$(stat -c '%s %Y' "$APP_PROGRAM")

if [ "$(cat "$unpacked/version" 2>/dev/null)" != "$version" ]; then
    rm -rf "$unpacked"
    mkdir -p "$unpacked"
    cd "$unpacked"
    "$APP_PROGRAM" --appimage-extract >/dev/null
    echo "$version" >version
fi
export APPDIR="$unpacked/squashfs-root" APPIMAGE="$APP_PROGRAM"
# Its settings are its own, and leave with it: see remove in the agent.
export HOME="/data/homes/$APP_ID"
mkdir -p "$HOME"
cd /files 2>/dev/null || cd /data
again=81 # what LibreOffice answers the first time, for one to begin it again

while [ "$again" = 81 ]; do
    again=0
    "$APPDIR/AppRun" || again=$?
done
exit "$again"
