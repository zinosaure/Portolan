#!/bin/bash
# Looks for what must never be published, in the files of git and in its whole history: keys, tokens, and the private
# words of the owner (addresses, names, paths), one by line in the file given. That list stays out of the repository.
#   tools/leaks.sh <file of private words>
set -euo pipefail
cd "$(dirname "$0")/.."
words=${1:?usage: tools/leaks.sh <file of private words>}
[ -s "$words" ] || { echo "$words: no private words to look for" >&2; exit 1; }
found=0

look() { # what, then the options of grep
    local what=$1
    shift

    if git grep -nI "$@" -- ':!tools/leaks.sh'; then
        echo "^ $what, in the files" >&2
        found=1
    fi

    if git log --all -p --no-color -- ':!tools/leaks.sh' | grep "$@" | head -5 | grep .; then
        echo "^ $what, in the history" >&2
        found=1
    fi

    if git log --all --format='%an %ae%n%cn %ce%n%B' | grep "$@" | sort -u | head -5 | grep .; then
        echo "^ $what, in the commits" >&2
        found=1
    fi
}

look "a token" -E '(gh[pousr]_|github_pat_|dckr_pat_|sk-ant-)[A-Za-z0-9_-]{20,}'
look "a private key" -E -e '-----BEGIN [A-Z ]*PRIVATE KEY-----|PrivateKey *= *[A-Za-z0-9+/]{42}'
look "a private word" -iF -f <(grep -v '^$' "$words")

if [ $found = 0 ]; then
    echo "nothing private found"
fi
exit $found
