#!/usr/bin/env bash
# Bootstrap a missing default index. Never adopt an existing user's DB.
set -euo pipefail
umask 077
unset CDPATH

fail() { echo "prepare-index: $*" >&2; exit 1; }
[[ $# == 1 && -n $1 ]] || fail "usage: prepare-index.sh WORKTREE"
skill=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
tool=${MANAZASHI_EXECUTABLE-"$skill/exec/mzci"}
[[ $tool == /* && -f $tool && -x $tool ]] || fail "expected an absolute executable mzci path"

# Git hooks may export paths belonging to a different checkout.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
root=$(git -C "$1" rev-parse --show-toplevel) || fail "expected a Git worktree"
cd -- "$root"
# Resolve relative cache settings separately in each worktree.
index_path() {
  local db
  cd -- "$1" || return 1
  db=$("$tool" path "$1") || return 1
  [[ -n $db ]] || return 1
  if [[ $db == /* ]]; then printf '%s\n' "$db"; else printf '%s/%s\n' "$1" "$db"; fi
}

db=$(index_path "$root")
if [[ -f $db ]]; then
  echo existing
  exit 0
fi
[[ ! -e $db && ! -L $db && ! -e $db.lock ]] || fail "destination unavailable: $db"
dir=$(dirname -- "$db")
mkdir -p -- "$dir"
tmp=$(mktemp -d "$dir/.mzci-prepare.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
git worktree list --porcelain -z >"$tmp/worktrees"

# A hard link publishes the completed snapshot without replacing a concurrent
# winner. The staged DB and all of its temporary sidecars are private.
publish() {
  [[ ! -e $db.lock ]] || fail "destination locked: $db"
  if ln "$1" "$db" 2>/dev/null; then
    echo "$2"
  elif [[ -f $db ]]; then
    echo existing
  else
    fail "cannot publish index at $db"
  fi
  exit 0
}

while IFS= read -r -u 3 -d '' field; do
  [[ $field == 'worktree '* ]] || continue
  other=${field#worktree }
  [[ $other != "$root" && -d $other ]] || continue
  source_db=$(index_path "$other") || continue
  [[ -f $source_db && $source_db != "$db" ]] || continue
  # Use a fixed .backup argument so paths never enter SQLite shell syntax.
  # Release an incompatible copy before trying another large database.
  rm -rf -- "$tmp/attempt"
  stage=$tmp/attempt
  mkdir "$stage"
  (cd "$stage" && sqlite3 -batch -readonly "$source_db" '.backup seed.sqlite') || continue
  seed=$stage/seed.sqlite
  owner=$(sqlite3 -readonly "$seed" "select value from meta where key='root'") || continue
  [[ $owner == "$other" ]] || continue
  if "$tool" update --db "$seed" --adopt "$root" >"$tmp/update.log" 2>&1 &&
     [[ $(sqlite3 -readonly "$seed" "select value from meta where key='root'") == "$root" ]]; then
    publish "$seed" adopted
  fi
done 3<"$tmp/worktrees"
rm -rf -- "$tmp/attempt"

"$tool" rebuild --db "$tmp/fresh.sqlite" "$root" >/dev/null
publish "$tmp/fresh.sqlite" rebuilt
