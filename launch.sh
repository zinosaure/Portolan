#!/bin/bash
# Starts Portolan. The first time, it writes the settings (.env) and the folders to share
# (docker-compose.override.yaml): both are yours to change, and are never written again.
#   ./launch.sh           start, or restart after a change
#   ./launch.sh --build   the same with an image built from these sources
set -euo pipefail
cd "$(dirname "$0")"

say() { printf '\n%s\n' "$*"; }

if ! docker compose version >/dev/null 2>&1; then
    say "Docker with its compose plugin is needed: https://docs.docker.com/engine/install/" >&2
    exit 1
fi
if [ "$(id -u)" = 0 ] && [ -z "${PUID:-}" ] && ! grep -qs '^PUID=[1-9]' .env; then
    say "Run this as the account that owns the folders to share, not as root. Or name it: PUID=1000 PGID=1000 ./launch.sh" >&2
    exit 1
fi

if [ ! -e .env ]; then
    # The address this machine uses to reach the internet.
    address=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1)
    if [ -z "$address" ]; then
        say "No address found for this machine: copy .env.example to .env and fill it in." >&2
        exit 1
    fi
    page=$address
    case "$address" in
        10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].*) ;;
        *) page=127.0.0.1 # on the internet: the pairing page stays inside
           say "$address is a public address. The pairing page is kept on 127.0.0.1: reach it with ssh -L 8097:127.0.0.1:8097 $address" ;;
    esac
    {
        echo "# Written by launch.sh. Every setting is explained in .env.example."
        echo "PUID=${PUID:-$(id -u)}"
        echo "PGID=${PGID:-$(id -g)}"
        echo "TZ=$(cat /etc/timezone 2>/dev/null || readlink /etc/localtime 2>/dev/null | sed 's|.*zoneinfo/||' | grep . || echo UTC)"
        echo "PORTOLAN_NAME=$(hostname)"
        echo "PORTOLAN_LOCAL=http://$address:8096"
        echo "PORTOLAN_PUBLIC="
        echo "PORTOLAN_ADDRESS=0.0.0.0"
        echo "PORTOLAN_PAGE_ADDRESS=$page"
        echo "PORTOLAN_DATA=./.data"
        echo "PORTOLAN_SITES=off"
        files=docker-compose.yaml:docker-compose.override.yaml
        if [ -e /dev/dri/renderD128 ]; then
            echo "RENDER_GID=$(stat -c %g /dev/dri/renderD128)"
            files=$files:docker-compose.gpu.yaml
        fi
        echo "COMPOSE_FILE=$files"
    } >.env
fi

if [ ! -e docker-compose.override.yaml ]; then
    # Of the account that Portolan runs as, which is not the one running this when that is root.
    home=$(getent passwd "${PUID:-$(id -u)}" | cut -d: -f6)
    home=${home:-$HOME}
    downloads=$(HOME=$home xdg-user-dir DOWNLOAD 2>/dev/null || true)
    if [ -z "$downloads" ] || [ "$downloads" = "$home" ]; then downloads=$home/Downloads; fi
    if [ ! -d "$downloads" ]; then
        mkdir -p "$downloads"
        [ "$(id -u)" != 0 ] || chown "${PUID:-0}:${PGID:-${PUID:-0}}" "$downloads"
    fi
    cat >docker-compose.override.yaml <<EOF
# The folders you give to the phones. Then ./launch.sh again.
#   /browsable/Name     they may change what is in it
#   /readonly/Name:ro   they may only look at it
services:
    portolan:
        volumes:
            - "$downloads:/browsable/Downloads"
EOF
fi

# Adds a compose file to those of .env, or takes it out.
optional() {
    if [ "$2" = no ]; then
        sed -i "/^COMPOSE_FILE=/s|:$1||" .env
    elif ! grep -q "^COMPOSE_FILE=.*$1" .env; then
        [ -z "$(tail -c1 .env)" ] || echo >>.env
        grep -q '^COMPOSE_FILE=' .env || echo "COMPOSE_FILE=docker-compose.yaml:docker-compose.override.yaml" >>.env
        sed -i "/^COMPOSE_FILE=/s|\$|:$1|" .env
    fi
}

# The two VPNs, for those who asked for them: docs/vpn.md.
if [ -e gluetun.env ]; then
    optional docker-compose.gluetun.yaml yes
    grep -q '^GLUETUN_KEY=.' .env || echo "GLUETUN_KEY=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" >>.env
    chmod 600 .env gluetun.env
else
    optional docker-compose.gluetun.yaml no
fi
if grep -q '^WIREGUARD_ADDRESS=.' .env; then
    optional docker-compose.wireguard.yaml yes
else
    optional docker-compose.wireguard.yaml no
fi

data=$(sed -n 's/^PORTOLAN_DATA=//p' .env | tail -1)
data=${data:-./.data}
mkdir -p "$data"

# The applications of this computer that the app shows, for those who named some: docs/apps.md.
apps=$(sed -n 's/^PORTOLAN_APPS=//p' .env | tail -1 | tr -d ' ')

# Once there, that file stays, even when none is named any more: the folders given to them in docker-compose.override.yaml would belong to nothing, and
# Compose would refuse all of it.
if [ -n "$apps" ] || grep -q '^COMPOSE_FILE=.*docker-compose.apps.yaml' .env; then
    optional docker-compose.apps.yaml yes
    grep -q '^APPS_KEY=.' .env || echo "APPS_KEY=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')" >>.env
    # shellcheck disable=SC2016 # for Compose to read
    profiles='COMPOSE_PROFILES=${PORTOLAN_APPS}'

    # Compose reads .env from top to bottom: this one has to be below PORTOLAN_APPS, wherever that was written.
    if grep -qxF "$profiles" .env || ! grep -q '^COMPOSE_PROFILES=' .env; then
        kept=$(grep -vxF "$profiles" .env)
        printf '%s\n%s\n' "$kept" "$profiles" >.env
    fi
    chmod 600 .env
    mkdir -p "$data"/apps/{vscode,appimage/program,windows/program,windows/proton}

    for one in vscode appimage windows; do # Compose leaves running those that are no longer named
        [[ ,$apps, = *,$one,* ]] || docker rm -f "portolan-$one" >/dev/null 2>&1 || true
    done
fi
chmod 700 "$data"
# Run as root for another account: that account has to read what was made here.
if [ "$(id -u)" = 0 ]; then
    find "$data" -user 0 -exec chown -h "$(sed -n 's/^PUID=//p' .env | tail -1):$(sed -n 's/^PGID=//p' .env | tail -1)" {} +
fi
# Passwords kept in a file of their own: .env can then use the names it gives, as in PORTOLAN_PASSWORD=${MY_PASSWORD}.
secrets=$(sed -n 's/^PORTOLAN_SECRETS=//p' .env | tail -1)

if [ -n "$secrets" ]; then
    set -a
    # shellcheck source=/dev/null
    . "$secrets"
    set +a
fi
if [ "${1:-}" = --build ]; then
    docker compose build --build-arg VERSION="$(cat VERSION)" portolan
else
    docker compose pull --quiet 2>/dev/null || say "No image could be downloaded: using the one already here, or building it."
fi
# The images of the applications are made here, when they are not there or when ./apps has changed. Whatever goes wrong with them, Portolan starts.
sources=$(find apps -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum | cut -c1-20)
missing=()

for one in ${apps//,/ }; do
    built=$data/apps/$one.built

    if [ "${1:-}" = --build ] || [ "$(cat "$built" 2>/dev/null)" != "$sources" ] || ! docker image inspect "portolan-app-$one" >/dev/null 2>&1; then
        say "Building the image of $one: a few minutes the first time."
        if docker compose build "$one"; then
            echo "$sources" >"$built"
        else
            say "The image of $one could not be built. It takes the internet, and a recent Docker Compose: this one is $(docker compose version --short)." >&2
        fi
    fi
    docker image inspect "portolan-app-$one" >/dev/null 2>&1 || missing+=("$one")
done
services=$(docker compose config --services)

for one in "${missing[@]}"; do
    services=$(grep -vxF "$one" <<<"$services")
done
# shellcheck disable=SC2086 # one word for each
docker compose up -d $services

say "To pair a phone: http://$(docker compose port portolan 8097)/active/pairing"
if [ -n "$(docker exec portolan printenv PORTOLAN_PASSWORD)" ]; then
    echo "Password:     PORTOLAN_PASSWORD, from your settings"
elif [ ! -e "$data/password.json" ]; then
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        password=$(docker exec portolan portolan password 2>/dev/null) && break
        sleep 1
    done
    echo "Password:     ${password:-get it with: docker exec portolan portolan password}"
    echo "It is shown only this once. \"docker exec portolan portolan password\" makes a new one."
fi
