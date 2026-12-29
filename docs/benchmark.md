# Reference benchmarks

These measurements provide points of reference for real-world repositories.
They are not performance guarantees; results depend on the repository,
hardware, and software environment.

## Environment

- CPU: AMD Ryzen 9 7950X3D, 16 cores and 32 threads
- Memory: 124 GiB
- Storage: KIOXIA EXCERIA PRO NVMe SSD with Btrfs
- OS: Linux x86_64, kernel 7.1.4-gentoo
- SQLite: 3.53.1
- Go: 1.26.4
- Ruby: 4.0.6 with Prism
- hyperfine: 1.20.0

Query measurements run after three explicit warm-up iterations. The repository
checkouts had also been read and indexed before the recorded rebuilds, so the
rebuild measurements may benefit from a warm filesystem cache. They should not
be interpreted as cold-cache disk benchmarks.

Query timings use three warm-up runs followed by 30 measured runs. The tables
report the median and nearest-rank p95 elapsed time. Command output is discarded
after generation, so serialization is included while terminal rendering is not.
Search commands use a limit of 100,000 to include all results in these indexes.

Targets are selected from each index rather than fixed across repositories:

- `defs` uses the name with the most exact definitions.
- `refs` tests the 100 most-defined simple identifiers of at least three
  characters, then uses the one with the most reference candidates.
- `files` uses the path component present in the most indexed files.
- `outline` uses the file with the most symbols.
- `show` uses the symbol nearest the middle of that file.

## Rebuild refresh and Tree-sitter cost

Measured on 2026-12-23 (UTC) with manazashi `ecff3c5`, schema 5, and FTS5
enabled, against the same Rails and Rust revisions used elsewhere in this
document. This run used a different machine from the one listed under
[Environment](#environment): a cloud VM with four Intel Xeon 2.30 GHz vCPUs
and 15 GiB of memory, Linux 6.18.44, SQLite 3.45.1, and Go 1.27.5. Do not
compare its absolute times with sections measured on other machines.

Both checkouts were clean. Each version was built with the same Go toolchain.
After one warm-up rebuild per repository, versions ran in an interleaved order
for three rounds, one process at a time.

| Repository | Version | Median rebuild | Range |
| --- | --- | ---: | ---: |
| Rust | `2f02f58`, regular expressions for Rust | 32.48 s | 31.10–37.09 s |
| Rust | `b3830e1`, first Tree-sitter Rust extractor | 47.79 s | 46.24–61.09 s |
| Rust | `d47b6de`, before call indexing | 53.22 s | 47.97–54.57 s |
| Rust | `ecff3c5`, before concurrent scanning | 58.47 s | 54.09–66.59 s |
| Rails | `d47b6de`, before call indexing | 8.23 s | 8.14–9.92 s |
| Rails | `ecff3c5`, before concurrent scanning | 10.80 s | 10.40–12.20 s |

The versions differ in more than Rust extraction, and three runs on a shared
VM vary noticeably, so small differences are not conclusive. The step from
regular expressions to Tree-sitter for Rust is about 15 seconds, or 47%.

The indexes built by `ecff3c5` contain:

| Repository | Indexed files | Lines | Symbols | Calls | Relations | Database |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Rust | 60,740 | 5,071,502 | 297,985 | 892,073 | 27,403 | 874 MiB |
| Rails | 4,854 | 684,668 | 52,366 | 295,960 | 7,096 | 147 MiB |

### Where the time goes

This breakdown describes `ecff3c5`. See
[Later improvements](#later-improvements) for what changed afterwards.

Replacing the `sqlite3` process with one that discards its input left a median
of 46.82 seconds for Rust and 9.44 seconds for Rails, so most of the rebuild
time is spent in the Go process, including embedded Tree-sitter, rather than
waiting for SQLite.

The next table isolates extraction in memory over the indexed Rust and Ruby
files, without file reads, SQL generation, or SQLite. "C API" parses the same
sources with the same C runtime and grammars, without Go. The other rows use
the Go binding as used by `ecff3c5`, and each includes the work of the row above it. Values
are medians of three passes, or four for the C API.

| Work | Rust, 37,310 files | Ruby, 3,475 files |
| --- | ---: | ---: |
| Parse, C API | 18.57 s | 3.07 s |
| Parse, Go binding | 20.26 s | 4.72 s |
| Parse and extract symbols | 26.87 s | 5.41 s |
| Parse and extract symbols, calls, and relations | 30.73 s | 6.29 s |

- For the Rust repository, parsing in the Tree-sitter C runtime is itself the
  largest single cost. Removing binding overhead alone cannot make this
  rebuild fast.
- `go-tree-sitter` v0.25.0 routes every C allocation through Go. In a
  prototype that restored the C library allocator, the median parse time was
  14.30 seconds for Rust and 2.71 seconds for Ruby. That is below the C API
  row measured minutes earlier, which indicates the size of the VM's timing
  noise.
- Files were parsed sequentially, so rebuild did not benefit from additional
  cores.

### Dirty work trees

The first corpus tried in this investigation, a set of released Ruby gems, was
staged but not committed. These are single runs.
With 2,855 indexed dirty files, `rebuild` took 63.56 seconds, against 7.95
seconds after committing the same files. `currentDirtyHash` performed full
symbol extraction, and created new extractors, for every dirty file although it
used only the content hash. This cost roughly 19 ms per dirty file on this
machine. A prototype that skipped extraction took 7.78 seconds on the dirty
tree and produced the same `vcs_dirty_hash`.

The prototypes are not part of `ecff3c5`. Both changes were merged later, as
described below.

### Later improvements

Measured on 2026-12-23 and 2026-12-24 (UTC) on the same VM and repository
revisions.

[Pull request #9](https://github.com/katsyoshi/manazashi/pull/9) scans files
concurrently during rebuild, restores the C allocator for Tree-sitter, and
hashes dirty files without parsing them. Rust and Rails values are medians of
three interleaved runs, and the baseline was measured again in the same
session. The dirty corpus values are single runs with 300 dirty Ruby files among
2,855 indexed files.

| Full rebuild | `ecff3c5` | After #9 |
| --- | ---: | ---: |
| Rust | 55.15 s | 40.00 s |
| Rails | 10.72 s | 6.98 s |
| Ruby gem corpus, 300 dirty files | 13.85 s | 5.15 s |

The indexed rows were identical for Rust and Rails. Peak memory of the `mzci`
process on Rust rose from 104 MiB to 151 MiB with four workers.

[Pull request #10](https://github.com/katsyoshi/manazashi/pull/10) keeps
`update` incremental after an index is written from a dirty work tree. Before
it, each such update read and parsed every tracked file. Rust values before the
change are single runs, except the one-file case, which is two runs. Other
values are medians of three runs. These were measured at `4e16161`, before the
review fixes in the same pull request.

| Incremental update | After #9 | After #10 |
| --- | ---: | ---: |
| Rust, no change after a dirty update | 30.71 s | 0.46 s |
| Rust, 1 file changed after a dirty update | 23.6 s | 0.49 s |
| Rust, 10 files changed after a dirty update | 26.16 s | 0.68 s |
| Rust, 100 files changed after a dirty update | 36.30 s | 1.62 s |
| Rails, switch back 100 commits, 264 files changed | 9.47 s | 2.79 s |

These timings use a warm filesystem cache. After dropping the cache, a
one-file Rust update took 4.23 seconds in a single run.

### Rebuild target

The Rust repository rebuild should take at most 10 seconds, with 1 second as
the long-term goal. On this VM, neither `ecff3c5` nor the version after #9 meets
the 10-second target. The later version has not been measured on the machine
listed under [Environment](#environment).

## Rails

Repository snapshot:

- Rails `main`: `b6cb9ea7657ea46eb35fdd73b9b2174f7a93a8c0`
- Git-tracked files: 4,971
- Indexed files: 4,854
- Indexed lines: 684,668
- Symbols: 52,304
- SQLite database size: 128 MB

Build measurements were refreshed on 2026-08-10 (UTC) with manazashi
`e6d1ad2`. Ruby symbols are extracted by one embedded batch process per index
operation, with the existing per-file extractor retained as a fallback. This
predates the embedded Tree-sitter Ruby extractor; see
[the later refresh](#rebuild-refresh-and-tree-sitter-cost).

- Full rebuild: 3.94 seconds
- No-change incremental update: 0.04 seconds

For comparison, the previous implementation started a Ruby parser process for
each Ruby file and took 92.95 seconds to rebuild the same checkout. The batch
implementation was approximately 23.6 times faster. A bidirectional SQLite
`EXCEPT` comparison over path, language, kind, name, start and end positions,
signature, and context found no symbol differences between the two indexes.

The query measurements below were recorded on 2026-07-24 (UTC) with manazashi
`0a55e39fa7366beca0272457547b05f987eeab8b`:

| Command | Selected target | Results | Median | p95 |
| --- | --- | ---: | ---: | ---: |
| `defs` | `initialize` (1,169 exact definitions) | 1,419 rows | 23.06 ms | 24.41 ms |
| `refs` | `name` | 34 definitions, 17,888 candidates | 4.439 s | 4.477 s |
| `files` | path component `test` (2,728 files) | 2,857 rows | 15.36 ms | 16.17 ms |
| `outline` | `guides/assets/javascripts/@hotwired--turbo.js` | 618 symbols | 11.94 ms | 12.79 ms |
| `show` | `scrollToAnchor` at line 1,969 | 7 lines | 4.41 ms | 4.97 ms |
| `stats` | index summary | 1 object | 8.21 ms | 9.04 ms |
| `metrics` | default output | 7 rows | 5.43 ms | 5.98 ms |
| `status` | index status | 1 object | 16.21 ms | 16.87 ms |

### Rails merge-history updates

Measured on 2026-08-10 (UTC) with Manazashi
`e6d1ad2e05e8466524b3b718bf848556e23f217b`, schema 4, and FTS5 enabled.
The Rails history ended at the same `b6cb9ea7` revision used above.

This benchmark replays first-parent merge commits to approximate changes as
they reached the main branch. For each window, it rebuilds at the first parent
of the oldest selected merge, then checks out and incrementally updates through
each merge in chronological order. Checkout time is excluded from update time.
Direct main-branch commits between selected merges are included in the next
update interval.

The early-history window contains the first 105 first-parent merges. Later
windows contain the 100 merges ending near each named year boundary; the 2026
window ends at `b6cb9ea7`. Measurements used a local shared clone and warm
filesystem caches.

| Window | Merges | Baseline rebuild | Update total | Update median | Update p95 | Update max | Changed files median | Changed files p95 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2008–2010 early history | 105 | 1.12 s | 84.91 s | 427 ms | 2.412 s | 3.675 s | 43 | 422 |
| 2011 year-end | 100 | 1.85 s | 13.55 s | 109 ms | 260 ms | 760 ms | 3 | 18 |
| 2014 year-end | 100 | 2.16 s | 12.54 s | 97 ms | 295 ms | 715 ms | 2 | 19 |
| 2017 year-end | 100 | 2.35 s | 14.57 s | 116 ms | 295 ms | 749 ms | 2 | 13 |
| 2020 year-end | 100 | 2.84 s | 14.01 s | 128 ms | 252 ms | 921 ms | 2 | 11 |
| 2023 year-end | 100 | 3.33 s | 15.11 s | 119 ms | 277 ms | 1.587 s | 2 | 10 |
| 2026 latest | 100 | 3.88 s | 16.65 s | 140 ms | 393 ms | 579 ms | 2 | 13 |

Across the windows, Pearson correlation between changed-file count and update
time ranges from 0.966 to 0.988. Normal merge updates remain small as the
repository grows; the early-history outliers are large branch integrations of
hundreds of files rather than current-style small pull requests.

At the end of the 2026 window, SQLite `dbstat` accounted for 132.4 MiB of
pages. The `files_fts` tables used 36.4 MiB and `symbols_fts` used 25.5 MiB,
about 47% combined. This establishes storage share, not component update cost.
The history results do not justify table-selective updates: update time is
already strongly explained by the number of changed files, while splitting
dependent projections would require separate freshness tracking. Measure
internal build phases before considering component-specific update behavior.

### Indexed calls on Rails

Separate local comparison on Rails `b6cb9ea7`, Go 1.24.4, SQLite 3.46.1
with FTS5, Linux x86-64, two CPU quota and 8 GiB memory. The baseline
is the schema 4 implementation from PR #5. Each CLI query ran once for
warm-up and three times for the median wall time. All three JSON outputs
matched byte for byte with `impact --language ruby --calls --format json
--limit 10000 NAME`.

| Name | Parse on lookup | Schema 5 |
| --- | ---: | ---: |
| assert_valid_keys | 182.1 ms | 31.5 ms |
| save! | 1159.8 ms | 47.2 ms |
| valid? | 720.8 ms | 32.3 ms |

Single rebuilds took 8.47 s and 11.16 s respectively. The database grew
from 133,947,392 to 153,997,312 bytes (+15.0%) for 295,960 call sites and
7,096 relations. Single no-change updates took 101 ms and 93 ms.
These are snapshot measurements. The Ruby results do not measure Rust
performance or runtime dispatch accuracy.

### Rails tool benchmark

Run the [fixed procedures](../bench/context/README.md) on Rails `b6cb9ea7`.
Each cell gives **Total Output Bytes / Tool Calls** for mzci `741a5a7`
and ripgrep 15.2.0. All conditions passed the target checks.

| Task | mzci | Shell | impact --calls |
| --- | ---: | ---: | ---: |
| def_body | 2,596 / 2 | 48,864 / 2 | — |
| refs | 4,190 / 1 | 4,526 / 1 | — |
| find_file | 237 / 1 | 191 / 1 | — |
| outline | 1,642 / 1 | 13,341 / 1 | — |
| method_in_class | 4,025 / 2 | 11,653 / 1 | — |
| def_body_ambiguous | 7,111 / 2 | 28,092 / 2 | — |
| callers | 641 / 2 | 661 / 1 | 447 / 1 |

The caller task targets one known Ruby file. Two lines of leading context
happen to include each enclosing method declaration in this revision.
The method_in_class procedure illustrates the cost of an additional lookup
when a smaller output requires both outline and show.

### Historical Rails context size

Measured on 2026-11-19 (UTC) with manazashi `35f0464` against the same
`b6cb9ea7` revision. This compares the text an agent would receive for six
fixed navigation tasks: with manazashi (`mzci --format json`, default limits)
and without it (`rg` or `git ls-files`, plus whole-file reads capped at 2,000
numbered lines). Sizes are Unicode characters of each step's output; bytes
matched characters for every task. Procedures, targets, and the rationale for
each are in [`bench/context/README.md`](../bench/context/README.md). These are
fixed procedures, not measurements of real agent sessions or API tokens.

| Task | With | Without | With/without |
| --- | ---: | ---: | ---: |
| `def_body`: `ActiveRecord::Persistence#save` | 11,504 | 48,864 | 0.235 |
| `refs`: `assert_valid_keys` | 6,185 | 4,526 | 1.367 |
| `find_file`: `route_set` | 790 | 191 | 4.136 |
| `outline`: `core_ext/string/inflections.rb` | 3,280 | 13,341 | 0.246 |
| `method_in_class`: `ActionController::Metal#dispatch` | 6,233 | 11,653 | 0.535 |
| `def_body_ambiguous`: `ActiveModel::Errors#initialize` | 9,774 | 28,092 | 0.348 |

Tasks that would otherwise read a whole file shrink to 24–54% of the
characters. Much of that difference comes from reading a bounded range with
`show` instead of the whole file; the without condition does not use a ranged
read even where `rg -n` already reports the line, so these ratios measure the
default whole-file workflow, not index lookup versus text search alone. The `defs` listing accounts for most of the remaining cost: 9,614
of 11,504 characters in `def_body` and 8,657 of 9,774 in
`def_body_ambiguous`, both of which hit the default limit of 50 rows.
`refs` and `files` are larger than their text-search equivalents because the
JSON rows repeat field names and metadata that a `path:line:text` line or a
bare path omits.

The two groups have different targets. `defs`, `outline`, and `show` replace
whole-file reads, so they are where context size can shrink. `refs` and
`files` return every match, as `rg` and `git ls-files` do: `refs` returned 31
candidates against 32 `rg -w` lines, so narrowing has little room. Their goal
is parity with text search, a ratio near 1, which depends on per-row size
rather than on the index. With `--format text` the same queries produced 3,844
characters for `refs` and 407 for `files` at `35f0464`. Any advantage of
`refs` from separating definitions from candidates, such as avoiding a
follow-up read to find the definition, is outside these single-step
measurements.

#### After minimal default fields

Re-measured on 2026-11-19 (UTC) after navigation commands began returning
[minimal default fields](DESIGNS/output-fields.md), using an uncommitted
working tree on top of `35f0464`. The tasks, index, and without condition are
unchanged; only the with condition differs.

| Task | With | Without | With/without | Before |
| --- | ---: | ---: | ---: | ---: |
| `def_body` | 10,604 | 48,864 | 0.217 | 0.235 |
| `refs` | 4,190 | 4,526 | 0.926 | 1.367 |
| `find_file` | 237 | 191 | 1.241 | 4.136 |
| `outline` | 1,642 | 13,341 | 0.123 | 0.246 |
| `method_in_class` | 4,025 | 11,653 | 0.345 | 0.535 |
| `def_body_ambiguous` | 8,874 | 28,092 | 0.316 | 0.348 |

`outline` and `files` changed most: dropping the repeated `path` halved
`outline`, and `files` fell from 790 to 237 characters. `refs` drops below
parity by grouping candidates by file as `[line, text]` pairs with trimmed
text; dropping `language` alone had reached 5,621 characters. Candidate source
text, 2,686 characters here, is now most of the `refs` output. `defs` still
accounts for 8,714 of 10,604 characters in `def_body` and 7,757 of 8,874 in
`def_body_ambiguous`, both at the default limit of 50 rows. In text format,
`files` now produces 196 characters and `refs` is unchanged at 3,844.

## Go

Measured on 2026-07-24 (UTC):

- Go `master`: `a961f702a48edbfc044639775f4ffae692b7f0dc`
- manazashi: `0a55e39fa7366beca0272457547b05f987eeab8b`
- Git-tracked files: 15,671
- Indexed files: 13,660
- Indexed lines: 2,832,488
- Symbols: 218,928
- Full rebuild: 10.29 seconds
- No-change incremental update: 0.06 seconds
- SQLite database size: 468 MB

| Command | Selected target | Results | Median | p95 |
| --- | --- | ---: | ---: | ---: |
| `defs` | `main` (2,128 exact definitions) | 3,960 rows | 59.58 ms | 64.17 ms |
| `refs` | `test` | 69 definitions, 18,373 candidates | 31.694 s | 32.100 s |
| `files` | path component `src` (10,036 files) | 10,036 rows | 37.75 ms | 40.04 ms |
| `outline` | `src/syscall/zerrors_linux_loong64.go` | 1,915 symbols | 31.83 ms | 32.64 ms |
| `show` | `PR_SET_MM_MAP` at line 1,050 | 7 lines | 5.37 ms | 5.61 ms |
| `stats` | index summary | 1 object | 17.46 ms | 18.89 ms |
| `metrics` | default output | 11 rows | 8.21 ms | 8.82 ms |
| `status` | index status | 1 object | 18.29 ms | 19.09 ms |

### Go commit-history updates

Measured on 2026-08-10 (UTC) with Manazashi
`5053ef8ef4d3da3840dccef31bdd7b07338e6131`, schema 4, and FTS5 enabled.
The Go history ended at the same `a961f702` revision used above.

Go has only 40 first-parent merge commits in this history, so the Rails merge
methodology is not representative. Each Go window instead contains 100
consecutive first-parent commits ending near the named year boundary. The
benchmark rebuilds at the parent of the oldest selected commit, then checks out
and incrementally updates through the window. Checkout time is excluded from
update time. Measurements used a local shared clone and warm filesystem caches.

| Window | Commits | Baseline rebuild | Update total | Update median | Update p95 | Update max | Indexed files median | Indexed files p95 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2009 year-end | 100 | 0.56 s | 4.84 s | 41 ms | 87 ms | 150 ms | 1 | 6 |
| 2011 year-end | 100 | 0.89 s | 4.88 s | 42 ms | 79 ms | 179 ms | 0 | 5 |
| 2014 year-end | 100 | 3.11 s | 13.13 s | 77 ms | 390 ms | 1.736 s | 1 | 12 |
| 2017 year-end | 100 | 5.57 s | 13.83 s | 102 ms | 317 ms | 731 ms | 1 | 7 |
| 2020 year-end | 100 | 6.84 s | 24.40 s | 130 ms | 890 ms | 2.150 s | 1 | 18 |
| 2023 year-end | 100 | 8.26 s | 22.33 s | 135 ms | 631 ms | 1.923 s | 1 | 10 |
| 2026 latest | 100 | 10.25 s | 39.42 s | 222 ms | 1.155 s | 5.894 s | 2 | 16 |

The 2009 and 2011 trees keep canonical Go source under `src/pkg`. Manazashi's
built-in ignored directory names include `pkg`, so many source changes in those
windows are absent from the index. These timings describe the current default
configuration against historical trees, not complete indexing of early Go
source. The configuration currently permits adding ignored names but not
removing built-in names.

Correlation between files actually added, updated, or deleted in the index and
update time is 0.850 for 2009 and ranges from 0.961 to 0.997 for the later
windows. The 2026 maximum is a compiler refactor that changes 73 indexed files.

At the end of the 2026 window, SQLite `dbstat` accounted for 477.7 MiB of
pages. The `files_fts` tables used 124.4 MiB and `symbols_fts` used 98.1 MiB,
about 47% combined. As with Rails, this does not isolate FTS update time. The
history measurements show that normal updates remain small and that large
source changes, rather than total repository size alone, dominate the outliers.

## Rust

Initial parser-backed Rust indexing was measured on 2026-08-27 (UTC):

- Rust `main`: `bff8e12ff5e6bcd53dfb1dbccdcec80a60a856ed`
- manazashi: `75acf73ba27647eb343b620ea38e1a3d227e6420`
- Git-tracked files: 62,328
- Git-tracked Rust files: 38,504
- Indexed files: 60,740
- Indexed lines: 5,071,502
- Symbols: 297,985
- Full rebuild: 28.51 seconds
- SQLite database size: 816 MiB

This first measurement covers the full rebuild only. Query and history-update
measurements were intentionally deferred.

A 28.51-second rebuild is too expensive for the intended lightweight,
rebuildable-index workflow, so improving Rust indexing performance is required.
This result establishes the baseline but does not by itself identify the
bottleneck. Profile the build phases before attributing the cost to parsing,
symbol extraction, SQLite writes, FTS construction, or another component.
A later phase breakdown is recorded in
[Rebuild refresh and Tree-sitter cost](#rebuild-refresh-and-tree-sitter-cost).

### Rust Tree-sitter extraction investigation

Measured on 2026-09-04 (UTC) against the same Rust revision. Screening used one
warm-up followed by three measured rebuilds. An initial baseline run had a
27.903-second median; later paired runs were slower on the same machine, so
candidate decisions use measurements taken together rather than comparing
absolute times across runs.

Reusing one Rust parser for the full build was the only candidate that improved
the paired result, from a 31.105-second baseline median to 30.943 seconds, or
about 0.5%. A Tree-sitter query with definition captures did not improve the
screening time. Replacing `NamedChild` recursion with a `TreeCursor` regressed a
paired baseline from 31.709 seconds to 34.830 seconds, about 9.8%.

`perf` showed costs in both Tree-sitter parsing and Go/C traversal, but also in
SQL generation, SQLite, FTS construction, and garbage collection. Optimizing
the Tree-sitter call pattern alone therefore did not meet the investigation's
20% improvement target. The parser-reuse change was retained because it is
behavior-preserving and removes repeated parser setup; query and cursor-walk
experiments were discarded. A multiset comparison covering path, language,
kind, name, line, end line, column, signature, context, and duplicate counts
found no Rust symbol differences between the baseline and retained candidate.

## Elasticsearch Java

Measured on 2026-09-04 (UTC) against Elasticsearch
`b93625360f7f997b31c5262d98f0e33a8b833e2e`. The checkout contained 47,853
Git-tracked files, including 31,892 Java files and 6,742,371 Java lines. The
index contained 47,157 indexed files and 427,180 Java symbols; the SQLite
database was 1.54 GiB.

With one warm-up and three measured runs, the full rebuild median was 50.46
seconds. A no-change incremental update measured 1.372 seconds median. The
rebuild is intentionally a large Java stress case; the update includes the
tracked-file scan but does not reparse unchanged files.

## Terraform

Initial HCL-parser-backed Terraform indexing was measured on 2026-09-04 (UTC)
against [Google Cloud Foundation Fabric](https://github.com/GoogleCloudPlatform/cloud-foundation-fabric),
a monorepo of landing-zone blueprints and reusable Google Cloud modules.

Repository snapshot:

- Cloud Foundation Fabric `master`: `0734f00a59fd15cca6591eab7a3902627a5ac60b`
- manazashi: `93cd3c4d5f8ab5be03b55aacc7a227f77957c146`
- Git-tracked files: 2,984
- Git-tracked Terraform files: 1,000 (`799` `.tf`, `200` `.tfvars`, and one
  `.tf.json`)
- Indexed files: 2,946
- Indexed lines: 314,959
- Terraform lines: 95,998
- Symbols: 3,525 total, including 3,303 Terraform symbols
- SQLite database size: 41 MiB

This run used the same CPU, memory, storage class, and hyperfine version listed
above, with Linux 7.2.3, SQLite 3.53.3, Go 1.27.1-X:nodwarf5, and Terraform
1.15.1. `terraform fmt -check -recursive` succeeded against the checkout before
the result was recorded.

Full rebuild used three warm-up runs followed by 10 measured runs. No-change
incremental update used three warm-up runs followed by 30 measured runs.

| Operation | Mean | Median | Range |
| --- | ---: | ---: | ---: |
| Full rebuild | 951.8 ms | 944.3 ms | 937.9–987.6 ms |
| No-change incremental update | 196.4 ms | 196.3 ms | 192.8–203.4 ms |

The HCL parser extracted the following top-level Terraform definitions:

| Kind | Symbols |
| --- | ---: |
| `variable` | 1,539 |
| `resource` | 860 |
| `output` | 709 |
| `module` | 152 |
| `data` | 32 |
| `provider` | 8 |
| `check` | 3 |

This is primarily a parser-throughput and realistic-syntax baseline. Public
module and blueprint repositories do not necessarily have the same structure
or change patterns as a private production infrastructure repository. Query and
history-update measurements are deferred.
