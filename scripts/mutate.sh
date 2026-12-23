#!/usr/bin/env bash
# Plants small mistakes (mutants) in the code, runs the tests against each, and lists those that no
# test caught. CONTRIBUTING.md says when to run it, and what it doesn't try.
set -euo pipefail

# The one place that sets the version of gremlins. When it changes, check $mutations against it.
gremlins=github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.1
# A mutant can loop forever, or allocate until the machine has no memory left.
memory_limit=2G
time_limit=20s
# Each worker runs a go test of its own, so this also bounds the memory of all of them, to 8G. With
# gremlins' default, a worker for each CPU, a machine can run out of processes, and a test that
# fails for that reason counts as having caught its mutant.
workers=4
export GOMAXPROCS=2
# What gremlins turns each operator into, by the type of mutation: tokenMutations in its
# internal/engine/mappings.go. Its report shows the change only for a mutant that was run.
mutations='{
  "ARITHMETIC_BASE": {"+": "-", "-": "+", "*": "/", "/": "*", "%": "*"},
  "CONDITIONALS_BOUNDARY": {">": ">=", ">=": ">", "<": "<=", "<=": "<"},
  "CONDITIONALS_NEGATION": {"==": "!=", "!=": "==", ">": "<=", "<=": ">", "<": ">=", ">=": "<"},
  "INCREMENT_DECREMENT": {"++": "--", "--": "++"},
  "INVERT_ASSIGNMENTS": {"+=": "-=", "-=": "+=", "*=": "/=", "/=": "*=", "%=": "*="},
  "INVERT_BITWISE": {"&": "|", "|": "&", "^": "&", "&^": "&", "<<": ">>", ">>": "<<"},
  "INVERT_BWASSIGN": {"&=": "|=", "|=": "&=", "^=": "&=", "&^=": "&=", "<<=": ">>=", ">>=": "<<="},
  "INVERT_LOGICAL": {"&&": "||", "||": "&&"},
  "INVERT_LOOPCTRL": {"break": "continue", "continue": "break"},
  "INVERT_NEGATIVES": {"-": "+"},
  "REMOVE_SELF_ASSIGNMENTS": {"+=": "=", "-=": "=", "*=": "=", "/=": "=", "%=": "=", "&=": "=",
    "|=": "=", "^=": "=", "&^=": "=", "<<=": "=", ">>=": "="}
}'

usage() {
  cat <<'EOF'
Usage: scripts/mutate.sh <base commit>
       scripts/mutate.sh <package directory>...

With a base commit, changes only the code that differs from where the branch left it.
With package directories, changes all of their code, and that of the packages below them.

Exits with 0 when the run finished, even if it lists mutants that no test caught.
EOF
}

fail() {
  echo "$1" >&2
  exit 1
}

case ${1-} in
-h | --help)
  usage
  exit
  ;;
"" | -*)
  usage >&2
  exit 2
  ;;
esac
command -v jq >/dev/null || fail "scripts/mutate.sh needs jq to read the report of gremlins"

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)

base=""
if [[ $# == 1 ]] && commit=$(git -C "$root" rev-parse --verify --quiet --end-of-options "$1^{commit}"); then
  [[ ! -d "$1" ]] || fail "$1 is both a commit and a directory: write ./$1 for the directory"
  base=$1
  scope=(--diff "$commit")
else
  scope=()
  for arg in "$@"; do
    dir=${arg%/...}
    [[ -d "$dir" ]] || fail "$arg is neither a base commit nor a package directory"
    dir=$(cd "$dir" && pwd -P)
    [[ "$dir/" == "$root/"* ]] || fail "$arg is outside $root"
    scope+=(".${dir#"$root"}")
  done
fi
cd "$root"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
report=$work/report.json

# gremlins writes each mutant's file outside the working tree. Its own list would also hold the
# mutants that a test caught, so it is told to print only a status that no mutant ends in.
# --retry-timed-out runs a mutant that ran out of time again, alone, since the others may have
# slowed it down.
status=0
go run "$gremlins" unleash --cross-package \
  --test-memory-limit "$memory_limit" --timeout-min "$time_limit" --timeout-max "$time_limit" \
  --workers "$workers" --test-map-workers "$workers" --retry-timed-out \
  --output-statuses r --output "$report" "${scope[@]}" >&2 || status=$?
# go run turns every failure into 1, so the report tells a run that finished from one that didn't:
# 19 is a run without a single verdict, and 20 a diff without a Go file that this platform builds.
if [[ ! -s "$report" ]] || ! jq -e '.verdict.exit_code // 0 | IN(0, 19, 20)' "$report" >/dev/null; then
  fail "gremlins didn't finish (exit status $status)"
fi

if jq -e '[.files[]?.mutations[]? | select(.status != "SKIPPED")] == []' "$report" >/dev/null; then
  if [[ -n "$base" ]]; then
    echo "Nothing was tested: gremlins found nothing to change in the code that differs from where the branch left $base."
    echo "If only tests changed, name the packages whose code they test, as in: scripts/mutate.sh ./internal/install"
  else
    echo "Nothing was tested: gremlins found nothing to change in $*."
  fi
  exit
fi

# For a mutant that no test reaches, the line and the operator that would change come from the
# source. Columns count bytes, hence LC_ALL=C.
jq -r '.files[].mutations[] | select(.status == "NOT COVERED")
    | [(.id | split(":")[0]), .line, .column, .end_column, .id] | @tsv' "$report" |
  while IFS=$'\t' read -r file line column end id; do
    LC_ALL=C awk -v line="$line" -v from="$column" -v to="$end" \
      'NR == line { print substr($0, from, to - from); print; exit }' "$file" |
      jq -Rn --arg id "$id" '{($id): {operator: input, line: input}}'
  done >"$work/uncovered.json"

jq -r --argjson mutations "$mutations" --slurpfile uncovered "$work/uncovered.json" '
  ($uncovered | add // {}) as $source
  | def file: .id | split(":")[0];
    def with_status($status): map(select(.status == $status));
    def lines($sign): split("\n")[] | "    \($sign) \(sub("^\\s+"; ""))";
    # What the source tells of a mutant whose change gremlins did not report.
    def change($operator): $mutations[.type][$operator] as $new
      | ": \($operator) " + if $new then "to \($new)" else "(unknown change)" end;
    def section($title):
      if . == [] then empty else
        "\($title) (\(length)):",
        (sort_by(file, .line, .column)[]
          | $source[.id] as $line
          | "  \(file):\(.line):\(.column) \(.type)"
            + if $line then change($line.operator) else "" end
            + if .reason then " (\([.reason, .reason_detail // empty] | join(": ")))" else "" end,
            if $line then $line.line | lines(" ") else (.original // empty | lines("-")), (.mutated // empty | lines("+")) end),
        ""
      end;
    [.files[].mutations[] | select(.status != "SKIPPED")]
    | with_status("KILLED") as $caught
    | with_status("LIVED") as $lived
    | with_status("NOT COVERED") as $unreached
    | (. - $caught - $lived - $unreached) as $undecided
    | ($lived | section("No test caught")),
      ($unreached | section("No test reaches")),
      ($undecided | section("No verdict")),
      "\(length) mutants: \($caught | length) caught, \($lived + $unreached | length) not caught, "
      + "\($undecided | length) without a verdict"
' "$report"
