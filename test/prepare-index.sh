#!/usr/bin/env bash
# Run from any directory with the path to a freshly built mzci.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd -P)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tmp=$(cd "$tmp" && pwd -P)
skill="$tmp/installed skill"
mkdir -p "$skill/exec"
cp -R "$here/skills/manazashi/scripts" "$skill/"
cp "$1" "$skill/exec/mzci"
tool="$skill/exec/mzci"
prepare="$skill/scripts/prepare-index.sh"
unset MANAZASHI_EXECUTABLE
export MANAZASHI_CACHE_DIR="$tmp/cache's directory" XDG_CONFIG_HOME="$tmp/config"

main="$tmp/main tree"
other="$tmp/feature's tree"
git init -q "$main"
echo 'def original; end' >"$main/file.rb"
git -C "$main" add file.rb
git -C "$main" -c user.name=test -c user.email=test@example.org commit -qm initial
git -C "$main" worktree add -q --detach "$other"
echo 'def modified; end' >"$other/file.rb"
cd "$tmp"
[[ $("$prepare" "$main") == rebuilt ]]
base=$("$tool" path "$main")
cp "$base" original.sqlite
target=$("$tool" path "$other")
[[ $target != "$base" ]]
[[ $("$prepare" "$other") == adopted ]]
[[ $(sqlite3 "$target" "select value from meta where key='root'") == "$other" ]]
[[ $(sqlite3 "$target" 'select name from symbols') == modified ]]
cmp original.sqlite "$base"
cp "$target" feature.sqlite
[[ $("$prepare" "$other") == existing ]]
cmp feature.sqlite "$target"

# Indexes at the flat path of earlier versions are found without moving them.
flat="$MANAZASHI_CACHE_DIR/$(basename "$base")"
[[ $(dirname "$base") == $(dirname "$target") ]]
[[ $base != "$flat" ]]
mv "$base" "$flat"
rm "$target"
[[ $("$prepare" "$main") == existing ]]
[[ $("$prepare" "$other") == adopted ]]
[[ -f $target && ! -e $base ]]
cmp original.sqlite "$flat"

# Incompatible settings force a fresh build at the project-configured path.
third="$tmp/third"
git -C "$main" worktree add -q --detach "$third"
printf 'max_bytes = 9999\ndb = ".local/index.sqlite"\n' >"$third/.manazashi.toml"
export MANAZASHI_EXECUTABLE="$tool"
[[ $("$prepare" "$third") == rebuilt ]]
[[ $(sqlite3 "$third/.local/index.sqlite" 'select name from symbols') == original ]]
if MANAZASHI_EXECUTABLE=relative "$prepare" "$main" 2>/dev/null; then exit 1; fi

# Concurrent bootstraps must leave one complete snapshot and no staging files.
export MANAZASHI_CACHE_DIR=.cache
"$prepare" "$main" >first &
pid=$!
"$prepare" "$main" >second
wait "$pid"
[[ $(sqlite3 "$main"/.cache/*/*.sqlite 'pragma integrity_check') == ok ]]
[[ $(sort first second) == $'existing\nrebuilt' ]]
[[ -z $(find "$main/.cache" -name '.mzci-prepare.*') ]]
echo PASS
