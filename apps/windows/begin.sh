#!/bin/sh
# Begins a program made for Windows. Each has a disk C: of its own: what one installs does not disturb the others.
set -eu
export WINEPREFIX="/data/wine/$APP_ID"

# Proton as it is published, or a Wine made from it.
near=/data/proton

for one in /data/proton/files /data/proton/*/files /data/proton /data/proton/*; do
    if [ -x "$one/bin/wine" ]; then
        [ -z "$(find -L "$one" -path '*dxvk*' -name '*.dll' -print -quit)" ] || near=$one # another release beside it has other ones
        export WINEPREFIX="/data/proton-wine/$APP_ID" PATH="$one/bin:$PATH" LD_LIBRARY_PATH="$one/lib64:$one/lib:$one/lib/x86_64-linux-gnu"
        break
    fi
done

# Wine makes its disk C: the first time, and brings it up to date when it changes.
version=$(wine --version)

if [ "$(cat "$WINEPREFIX/portolan" 2>/dev/null)" != "$version" ]; then
    mkdir -p "$WINEPREFIX"
    wineboot --update
    wineserver --wait
    echo "$version" >"$WINEPREFIX/portolan"
fi
# What is saved in the usual folders outlives the program: only its settings leave with it, see remove in the agent.
for person in "$WINEPREFIX"/drive_c/users/*; do
    for one in Documents Desktop Downloads Music Pictures Videos "Saved Games"; do
        if [ "$(basename "$person")" != Public ] && [ ! -L "$person/$one" ]; then
            mkdir -p "/data/home/$one"
            cp -rn "$person/$one/." "/data/home/$one/" 2>/dev/null || true
            rm -rf "${person:?}/$one"
            ln -s "/data/home/$one" "$person/$one"
        fi
    done
done
# The files of the server are the disk F:.
ln -sfn /files "$WINEPREFIX/dosdevices/f:"

# DXVK and VKD3D make Vulkan of the 3D of Windows. They come with Proton, or in folders of their own beside it.
if [ -d /data/proton ]; then
    find -L "$near" -type f \( -path '*dxvk*' -o -path '*vkd3d*' \) -name '*.dll' \( -path '*/x64/*' -o -path '*x86_64*' -o -path '*/lib64/*' \) \
        -exec cp {} "$WINEPREFIX/drive_c/windows/system32/" \; # one by one: two of the same name would stop it
    find -L "$near" -type f \( -path '*dxvk*' -o -path '*vkd3d*' \) -name '*.dll' \( -path '*/x32/*' -o -path '*/x86/*' -o -path '*i386*' \) \
        -exec cp {} "$WINEPREFIX/drive_c/windows/syswow64/" \; 2>/dev/null || true # a Wine of 64 bits only has none
    export WINEDLLOVERRIDES="$WINEDLLOVERRIDES;d3d8,d3d9,d3d10core,d3d11,dxgi,d3d12,d3d12core=n,b"
fi

wine reg add 'HKCU\Control Panel\Desktop' /v LogPixels /t REG_DWORD /d "$APP_DPI" /f >/dev/null
# It draws the title of its windows itself: the window manager gives them none, and half of it would show when the phone turns.
wine reg add 'HKCU\Software\Wine\X11 Driver' /v Decorated /d N /f >/dev/null
# Wine draws only a corner of the windows of the programs that know nothing of dense screens: it is told that this one does.
name=$(basename "$APP_PROGRAM")
wine reg add "HKLM\\Software\\Microsoft\\Windows NT\\CurrentVersion\\Image File Execution Options\\$name" /v dpiAwareness /t REG_DWORD /d 2 /f >/dev/null
cd "$(dirname "$APP_PROGRAM")"
status=0
# shellcheck disable=SC2086 # several words, or none
wine "./$name" ${APP_ARGUMENTS:-} || status=$?
wineserver --wait # some only begin another one, and leave
exit "$status"
