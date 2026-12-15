# Tool benchmark

Run fixed navigation tasks against the same repository snapshot. Each
condition reports two metrics without invoking a model.

- **Total Output Bytes** sums raw stdout bytes from every step (`wc -c`),
  including spaces, JSON syntax, repeated results and trailing newlines.
  Exclude stderr, arguments and the benchmark report.
- **Tool Calls** counts one logical retrieval per `step`. A shell pipeline
  implementing one lookup or numbered read counts once. Index preparation,
  preflight, output validation and subprocesses internal to a tool are free.
  Put independent lookups in separate steps, even when they could run together.

Use Bash, Git, ripgrep, SQLite and a build of mzci supporting `impact --calls`.
Run against a clean checkout with a matching index. Task files are sourced
as shell code, so only use trusted files.

## Usage

```sh
WORK=/tmp/manazashi-context
git init -q "$WORK/rails"
git -C "$WORK/rails" remote add origin https://github.com/rails/rails.git
git -C "$WORK/rails" fetch -q --depth 1 origin b6cb9ea7657ea46eb35fdd73b9b2174f7a93a8c0
git -C "$WORK/rails" checkout -q FETCH_HEAD
go build -o "$WORK/mzci" ./cmd/mzci
"$WORK/mzci" rebuild --db "$WORK/rails.sqlite" "$WORK/rails"
bench/context/run.sh --steps --repo "$WORK/rails" --db "$WORK/rails.sqlite" \
  --mzci "$WORK/mzci" bench/context/rails-tasks.sh
```

`--steps` adds a per-call byte breakdown. Target is a correctness gate.
A failed command, empty lookup, missing target or failed evidence check
marks the condition NG and makes the run exit nonzero. Exclude NG rows
from comparisons. Run `bench/context/test.sh` for fixture tests.

## Procedure rules

- `with` uses mzci JSON queries except for the compact caller outline.
  `without` uses ripgrep, file listings or reads numbered up to 2,000 lines.
  `impact` uses one text query for the caller task.
- The body tasks compare bounded show output with whole-file reads. Each
  workflow can select the intended file from multiple hits. These costs
  depend on the chosen procedures, including fixed line numbers and ranges.
- For each entry in `TASKS`, define `NAME_target`, `NAME_with` and
  `NAME_without`. Optionally define `NAME_impact` and `NAME_check`.
  A known file path can appear in arguments. Use `require_output` in
  `NAME_check` to require specific strings in stdout across all conditions.
  These checks establish minimum evidence, not exhaustive semantic parity.

## Targets

Targets are commonly visited Rails core APIs, chosen before measuring rather
than for their output size.

| Task | Target | Why |
| --- | --- | --- |
| `def_body` | `ActiveRecord::Persistence#save` | Common method name with many same-named definitions in Active Record. |
| `refs` | `assert_valid_keys` | Moderately used helper with a single definition. |
| `find_file` | `routing/route_set.rb` | File lookup by name fragment. |
| `outline` | `core_ext/string/inflections.rb` | Mid-sized file whose structure is the question. |
| `method_in_class` | `ActionController::Metal#dispatch` | Known file, one method of interest. |
| `def_body_ambiguous` | `ActiveModel::Errors#initialize` | Extremely common name; `defs` hits its default limit of 50. |
| `callers` | Three methods around `assert_valid_keys` in Active Model callbacks | Compare refs plus outline, two lines of leading rg context and impact with all three call lines and enclosing names required. |

In `def_body`, the first `rg` hit in path order is a comment in
`attribute_methods.rb`, not the definition; the without condition still reads
`persistence.rb` under the rule above.
