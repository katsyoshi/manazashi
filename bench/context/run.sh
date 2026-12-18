#!/usr/bin/env bash
# Measures output bytes and tool calls of fixed navigation procedures with and without
# manazashi. See bench/context/README.md.
set -euo pipefail

usage() {
  echo "usage: $0 [--steps] --repo REPO --db DB --mzci MZCI TASKFILE" >&2
  exit 2
}

show_steps=0
REPO= DB= MZCI= taskfile=
while [ $# -gt 0 ]; do
  case "$1" in
    --steps) show_steps=1; shift ;;
    --repo) REPO="$2"; shift 2 ;;
    --db) DB="$2"; shift 2 ;;
    --mzci) MZCI="$2"; shift 2 ;;
    -*) usage ;;
    *) taskfile="$1"; shift ;;
  esac
done
[ -n "$REPO" ] && [ -n "$DB" ] && [ -n "$MZCI" ] && [ -n "$taskfile" ] || usage

# Steps run inside $REPO, so resolve caller-relative paths first.
abspath() {
  case "$1" in
    /*) echo "$1" ;;
    */*) echo "$PWD/$1" ;;
    *) if [ -e "$1" ]; then echo "$PWD/$1"; else echo "$1"; fi ;;
  esac
}
REPO="$(abspath "$REPO")"
DB="$(abspath "$DB")"
MZCI="$(abspath "$MZCI")"

if ! "$MZCI" status --db "$DB" --format json >/dev/null 2>&1; then
  echo "error: index is not usable: $DB" >&2
  exit 1
fi

export LC_ALL=C
export RIPGREP_CONFIG_PATH=
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# mz SUBCOMMAND ARGS... runs mzci against the benchmark DB with JSON output.
mz() {
  local sub="$1"
  shift
  "$MZCI" "$sub" --db "$DB" --format json "$@"
}

# read_file PATH emulates an agent Read: the first 2,000 lines, numbered.
read_file() {
  head -n 2000 "$1" | awk '{ printf "%6d\t%s\n", NR, $0 }'
}

step_rows=()
cond_out=
cond_calls=0 cond_bytes=0 cond_failed=0

# empty_result FILE succeeds when a step printed nothing or an mzci JSON result
# with no rows: [], show with no lines, or refs with no definitions or
# candidates.
empty_result() {
  local body
  body="$(tr -d '[:space:]' <"$1")"
  case "$body" in
    "" | "[]" | *'"found":false'* | *'"lines":[]'* | *'"definitions":[],"candidates":[]'*) return 0 ;;
  esac
  return 1
}

# step LABEL CMD... runs CMD in the repository and measures its stdout.
step() {
  local label="$1"
  shift
  local out="$work/step"
  if ! (cd "$REPO" && "$@") </dev/null >"$out"; then
    echo "failed: $task/$cond/$label" >&2
    cond_failed=1
  fi
  local bytes
  bytes=$(wc -c <"$out" | tr -d ' ')
  cat "$out" >>"$cond_out"
  printf '%s\n' "$*" >>"$cond_out.cmd"
  cond_calls=$((cond_calls + 1))
  if empty_result "$out"; then
    cond_failed=1
  fi
  cond_bytes=$((cond_bytes + bytes))
  step_rows+=("| $task | $cond | $label | $bytes |")
}

# Require each piece of evidence in stdout, never in command arguments.
require_output() {
  local needle
  for needle in "$@"; do
    grep -qF -- "$needle" "$cond_out" || return 1
  done
}

# shellcheck source=/dev/null
. "$taskfile"

failed=0
echo "| Task | Condition | Total Output Bytes | Tool Calls | Target |"
echo "| --- | --- | ---: | ---: | --- |"
for task in "${TASKS[@]}"; do
  target_var="${task}_target"
  target="${!target_var}"
  conditions=(with without)
  if declare -F "${task}_impact" >/dev/null; then
    conditions+=(impact)
  fi
  for cond in "${conditions[@]}"; do
    cond_out="$work/$cond"
    : >"$cond_out"
    : >"$cond_out.cmd"
    cond_calls=0 cond_bytes=0 cond_failed=0
    "${task}_${cond}"
    check=OK
    if [ "$cond_failed" -ne 0 ] || [ "$cond_calls" -eq 0 ] ||
       ! grep -qF -- "$target" "$cond_out" "$cond_out.cmd"; then
      check=NG
    elif declare -F "${task}_check" >/dev/null && ! "${task}_check"; then
      check=NG
    fi
    if [ "$check" = NG ]; then failed=1; fi
    echo "| $task | $cond | $cond_bytes | $cond_calls | $check |"
  done
done

if [ "$show_steps" -eq 1 ]; then
  echo
  echo "| Task | Condition | Step | Output Bytes |"
  echo "| --- | --- | --- | ---: |"
  printf '%s\n' "${step_rows[@]}"
fi

exit "$failed"
