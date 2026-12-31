#!/bin/bash
# Starts a site, the server and an Android emulator, then runs the given tests, or all of them.
#   docker compose run --rm test bash test/run.sh files.py
set -euo pipefail
IMAGE='system-images;android-34;default;x86_64'
trap 'chown -R "$(stat -c %u:%g .)" test/out' EXIT

export PORTOLAN_STATE=/tmp/state PORTOLAN_APP=/tmp/app PORTOLAN_ROOTS=/tmp/roots PORTOLAN_DEFAULT_ROOT=Downloads PORTOLAN_READONLY=/tmp/readonly
# On another disk: what is deleted has to be copied there.
export PORTOLAN_TRASH=/dev/shm/bin PORTOLAN_TRASH_DAYS=60 PORTOLAN_HIDDEN=on
export PORTOLAN_HOST_PATHS=Films=/home/me/Films PORTOLAN_SITES=on PORTOLAN_KDRIVE=http://127.0.0.1:8020
export PORTOLAN_APPS=http://10.0.2.11:8090,http://10.0.2.12:8090,http://10.0.2.13:8090 PORTOLAN_APPS_KEY=only-for-the-tests
# Something answers at the second address, but it is not the server.
export PORTOLAN_NAME=attic PORTOLAN_LOCAL=http://10.0.2.2:8096 PORTOLAN_PUBLIC=http://10.0.2.2:8000
mkdir -p $PORTOLAN_TRASH $PORTOLAN_STATE/apps test/out/shelf/program
chmod 777 test/out/shelf test/out/shelf/program # the server of the test is root, the application is not
ln -s "$PWD/test/out/shelf" $PORTOLAN_STATE/apps/10.0.2.13
mkdir -p $PORTOLAN_APP $PORTOLAN_ROOTS/{Downloads,Films}
# The same APK posing as a newer one.
cp app/build/outputs/apk/x64/debug/app-x64-debug.apk $PORTOLAN_APP/portolan.apk
echo "{\"code\":999999,\"name\":\"9.9\",\"sha256\":\"$(sha256sum $PORTOLAN_APP/portolan.apk | cut -d' ' -f1)\"}" >$PORTOLAN_APP/update.json
test/out/portolan serve 2>test/out/server.log &
# Another one, for servers.py. ui.py knows its settings too.
mkdir -p /tmp/cellar/{state,roots/Wine}
PORTOLAN_TRASH=/none PORTOLAN_HIDDEN=off PORTOLAN_NAME=cellar PORTOLAN_LOCAL=http://10.0.2.2:8098 PORTOLAN_PUBLIC='' PORTOLAN_STATE=/tmp/cellar/state PORTOLAN_ROOTS=/tmp/cellar/roots \
    PORTOLAN_READONLY=/tmp/cellar/none PORTOLAN_DEFAULT_ROOT=Wine PORTOLAN_LISTEN=:8098 PORTOLAN_PAGE_LISTEN=:8099 \
    test/out/portolan serve 2>test/out/cellar.log &
python3 test/site.py 2>test/out/site.log &
python3 test/kdrive.py 2>test/out/kdrive.log &
python3 test/dav.py 2>test/out/dav.log &
# A third one, for exits.py, with a Gluetun and a real WireGuard, where the kernel has it.
mkdir -p /tmp/harbour/{state,roots/Downloads}
ours=$(wg genkey) theirs=$(wg genkey)

if ip link add wg-test type wireguard 2>/dev/null; then
    wg set wg-test listen-port 51820 private-key <(echo "$ours") peer "$(echo "$theirs" | wg pubkey)" allowed-ips 10.99.0.2/32
    ip address add 10.99.0.1/24 dev wg-test && ip link set wg-test up
    printf '[Interface]\nPrivateKey = %s\nAddress = 10.99.0.2/32\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = 10.0.2.2:51820\n' \
        "$theirs" "$(echo "$ours" | wg pubkey)" >/tmp/harbour/state/vpn.conf
fi
python3 test/gluetun.py 2>test/out/gluetun.log &
PORTOLAN_TRASH=/none PORTOLAN_NAME=harbour PORTOLAN_LOCAL=http://10.0.2.2:8094 PORTOLAN_PUBLIC='' PORTOLAN_STATE=/tmp/harbour/state PORTOLAN_ROOTS=/tmp/harbour/roots \
    PORTOLAN_READONLY=/tmp/harbour/none PORTOLAN_DEFAULT_ROOT=Downloads PORTOLAN_LISTEN=:8094 PORTOLAN_PAGE_LISTEN=:8095 \
    PORTOLAN_GLUETUN=Gluetun=http://127.0.0.1:8005,Travels=http://127.0.0.1:8005 PORTOLAN_GLUETUN_KEY=sesame PORTOLAN_GLUETUN_PROXY=127.0.0.1:8006,127.0.0.1:8006 PORTOLAN_GLUETUN_LISTS=/tmp/harbour/gluetun \
    test/out/portolan serve 2>test/out/harbour.log &
# A machine to open a terminal on: this one, with an account of its own. Its folders are those the server shows.
useradd -m -s /bin/bash me && echo 'me:sesame' | chpasswd && mkdir -p /run/sshd && ln -s $PORTOLAN_ROOTS/Films /home/me/Films
printf 'export LANG=C.UTF-8 PS1="$ "\n' >/home/me/.bash_profile
rm -f test/out/sshd*.log
ssh-keygen -A >/dev/null && /usr/sbin/sshd -o MaxStartups=100 -E "$PWD/test/out/sshd.log"
python3 test/television.py test/out/television.log &

# What the camera will see, for scan.py: it has to be there before the emulator starts.
# An upright phone only sees the left of it.
test/out/portolan pair | grep ^portolan: | tr -d '\n' | qrencode -o /tmp/code.png -s 7 -m 4
ffmpeg -loglevel error -y -i /tmp/code.png -vf 'pad=1280:960:(540-iw)/2:(oh-ih)/2:gray' test/out/camera.png

sdk.sh emulator platform-tools "$IMAGE"
echo no | avdmanager create avd -n test -k "$IMAGE" -d pixel_6 --force >/dev/null
emulator -avd test -no-window -no-audio -no-boot-anim -no-snapshot -gpu swiftshader_indirect \
    -camera-back imagefile:"$PWD/test/out/camera.png" -memory 4096 >test/out/emulator.log 2>&1 &
timeout 240 adb wait-for-device shell 'while [ "$(getprop sys.boot_completed)" != 1 ]; do sleep 1; done'
for _ in 1 2 3 4; do # its Wi-Fi does not always come up by itself
    timeout 40 adb shell 'until ping -c1 -W1 10.0.2.2 >/dev/null 2>&1; do sleep 1; done' && break
    adb shell 'svc wifi disable; sleep 2; svc wifi enable'
done
adb install -r app/build/outputs/apk/x64/debug/app-x64-debug.apk >/dev/null
adb shell settings put secure immersive_mode_confirmations confirmed # no lesson about full screen
for one in window_animation_scale transition_animation_scale animator_duration_scale; do
    adb shell settings put global $one 0 # or a tap lands where a panel was a moment before
done
echo "emulator ready"

status=0
[ $# -gt 0 ] || set -- scan.py alone.py update.py servers.py friends.py clouds.py exits.py exchanges.py media.py cast.py terminal.py apps.py files.py app.py
for test in "$@"; do
    # Whatever the last one left behind when it failed.
    adb shell locksettings clear --old 1234 >/dev/null 2>&1 || true
    adb shell pm clear io.github.zinosaure.portolan >/dev/null
    rm -f {$PORTOLAN_STATE,/tmp/cellar/state,/tmp/harbour/state}/devices.json
    python3 "test/$test" || status=1
done
adb logcat -d >test/out/logcat.txt
exit $status
