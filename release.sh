#!/bin/bash
# Prepares a version, then publishes it. See .claude/skills/release/SKILL.md first.
#   ./release.sh            builds and checks everything, publishes nothing
#   ./release.sh dev        the same, for one's own server: it offers its app to the phones, while they take the published ones from GitHub
#   ./release.sh publish    pushes the image, the tag and the GitHub release that were prepared
#
# PORTOLAN_KEY: a folder outside the repository, with release.jks and password (the key of the APK, made here if there is
# none) and private-words.txt, what must never be published (tools/leaks.sh).
# publish needs GITHUB_USERNAME and GITHUB_TOKEN, allowed to write packages and releases, then DOCKERHUB_USERNAME and DOCKERHUB_TOKEN: the same image is in both.
set -euo pipefail
cd "$(dirname "$0")"
: "${PORTOLAN_KEY:?the folder of the release key}"
export PORTOLAN_KEY
version=$(cat VERSION)
dev=''

if [ "${1:-}" = dev ]; then
    dev=-dev
fi
repository=zinosaure/Portolan
image=zinosaure/portolan # on Docker Hub, as docker-compose.yaml has it
twin=ghcr.io/$image
apk=android/app/build/outputs/apk/arm64/release/app-arm64-release.apk

[ -z "$(git status --porcelain)" ] || { echo "commit first: a release is made of what is in git" >&2; exit 1; }
notes=$(awk -v v="$version" '/^## \[/{p = index($0, "[" v "]") > 0; next} p' CHANGELOG.md)
[ -n "$notes$dev" ] || { echo "CHANGELOG.md says nothing about $version" >&2; exit 1; }
tools/leaks.sh "$PORTOLAN_KEY/private-words.txt"

if [ "${1:-}" != publish ]; then
    (cd android && docker compose build build)

    if [ ! -e "$PORTOLAN_KEY/release.jks" ]; then
        umask 077
        head -c 24 /dev/urandom | base64 >"$PORTOLAN_KEY/password"
        docker run --rm -u "$(id -u):$(id -g)" -v "$PORTOLAN_KEY:/key" portolan-android keytool -genkeypair -keystore /key/release.jks \
            -storepass:file /key/password -alias portolan -keyalg RSA -keysize 4096 -validity 20000 -dname "CN=Portolan"
        umask 022
        echo "A new key was made in $PORTOLAN_KEY. Keep a copy elsewhere: without it, no update will ever install."
    fi
    (cd android && docker compose run --rm -e PORTOLAN_DEV="$dev" build)
    code=$(awk -F'[.-]' '{print $1 * 10000 + $2 * 100 + $3}' VERSION)
    cp "$apk" server/app/portolan.apk
    printf '{"dev":%s,"code":%d,"name":"%s","size":%d,"sha256":"%s"}\n' "$([ -n "$dev" ] && echo true || echo false)" "$code" "$version$dev" \
        "$(stat -c %s "$apk")" "$(sha256sum "$apk" | cut -d' ' -f1)" >server/app/update.json
    docker build --target test --output type=cacheonly server # checks, and leaves no image behind
    tags=(-t "$image:$version$dev")
    [ -n "$dev" ] || tags+=(-t "$image:latest")
    docker build --build-arg VERSION="$version$dev" "${tags[@]}" \
        --label org.opencontainers.image.source="https://github.com/$repository" \
        --label org.opencontainers.image.licenses=MIT --label org.opencontainers.image.version="$version$dev" server

    if [ -n "$dev" ]; then
        echo "$image:$version$dev is ready, with its app: PORTOLAN_VERSION=$version$dev in .env, then ./launch.sh"
    else
        echo "$image:$version is ready, with its app. Try both, then: ./release.sh publish"
    fi
    exit 0
fi

: "${GITHUB_USERNAME:?}" "${GITHUB_TOKEN:?}" "${DOCKERHUB_USERNAME:?}" "${DOCKERHUB_TOKEN:?}"
docker image inspect "$image:$version" >/dev/null
[ "$(jq -r .dev server/app/update.json)" = false ] || { echo "the last one built is for development: ./release.sh first" >&2; exit 1; }
[ "$(sha256sum "$apk" | cut -d' ' -f1)" = "$(jq -r .sha256 server/app/update.json)" ] || { echo "the APK is not the one of the image" >&2; exit 1; }
read -r -p "Publish Portolan $version? Type the version: " typed
[ "$typed" = "$version" ] || exit 1

# The token goes through standard input and files of our own, never on a command line.
private=$(mktemp -d)
trap 'rm -rf "$private"' EXIT
printf 'header = "Authorization: Bearer %s"\n' "$GITHUB_TOKEN" >"$private/curl"
printf '%s' "$GITHUB_TOKEN" | DOCKER_CONFIG=$private docker login ghcr.io -u "$GITHUB_USERNAME" --password-stdin >/dev/null
printf '%s' "$DOCKERHUB_TOKEN" | DOCKER_CONFIG=$private docker login -u "$DOCKERHUB_USERNAME" --password-stdin >/dev/null

for tag in "$version" latest; do
    docker tag "$image:$tag" "$twin:$tag"
    DOCKER_CONFIG=$private docker push -q "$image:$tag"
    DOCKER_CONFIG=$private docker push -q "$twin:$tag"
done

git tag -a "v$version" -m "Portolan $version"
git push origin main "v$version"
upload=$(jq -n --arg v "$version" --arg notes "$notes" '{tag_name: "v\($v)", name: "Portolan \($v)", body: $notes}' |
    curl -fsS -K "$private/curl" -d @- "https://api.github.com/repos/$repository/releases" | jq -r .upload_url | sed 's/{.*//')
curl -fsS -K "$private/curl" -H 'Content-Type: application/vnd.android.package-archive' --data-binary "@$apk" \
    "$upload?name=portolan-$version.apk" | jq -r .browser_download_url
