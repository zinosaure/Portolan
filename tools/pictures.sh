#!/bin/bash
# After "docker compose run --rm test bash test/run.sh shots.py" in android/: the pictures of the README, made smaller.
set -euo pipefail
cd "$(dirname "$0")/.."
docker compose -f android/docker-compose.yaml run --rm --no-deps -T test bash -c '
    for one in test/out/readme-*.png; do
        name=${one##*/readme-}
        ffmpeg -loglevel error -y -i "$one" -vf "scale=480:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=200[p];[b][p]paletteuse=dither=none" "test/out/small-$name"
    done
    chown "$(stat -c %u:%g .)" test/out/small-*.png'

for one in android/test/out/small-*.png; do
    mv "$one" "docs/images/${one##*/small-}"
done
ls -l docs/images
