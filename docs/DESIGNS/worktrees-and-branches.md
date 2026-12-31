# Worktrees and branches

Status: proposal. "Current behavior" describes the implementation. The sections
under "Proposed direction" are not implemented unless they say otherwise.

## One problem, two shapes

A branch switch and a second worktree both ask the index to describe a
different set of files from the same repository. They differ in time: a work
tree shows one branch after another, while several worktrees exist at once.
Both should therefore use one mechanism for moving an index from one file set
to another, and differ only in where the resulting index is stored.

A work tree also has uncommitted changes, so its file set is not identified by
a branch name or commit alone. The unit being indexed is the work tree, not
the branch.

## Current behavior

- Each work tree has one default database, named after its absolute root path.
  Databases of one repository share a directory.
- After a branch switch, the database keeps the previous contents until
  `update` runs. The README offers optional Git hooks that do this.
- `update` compares the indexed revision with the current one and refreshes
  changed files in place.
- `status` reports whether the index is stale. Query commands do not.
- `update --adopt` accepts a database from another checkout.
- The skill's `prepare-index.sh` creates a missing index for a worktree. It
  copies a sibling worktree's database, updates the copy with `--adopt`, and
  falls back to `rebuild`. CLI users without the skill do not get this.

A project configuration cannot make worktrees share a database: its `db` value
must be relative and stay within the work tree. Only an explicit `--db` can
point several worktrees at one file.

## Options considered

### One database per work tree, moved by content difference

This extends the current design. Queries, the public schema, locking, and
`mzci sql` stay unchanged, and worktrees cannot affect each other. The cost is
that worktrees store mostly identical data.

### One database per branch

Returning to a branch would be fast, but storage grows with the number of
branches, most of which are rarely visited. A branch name does not describe
uncommitted changes, a detached HEAD, or a branch that has moved.

### One database per work tree, grouped by project

This is the first option with a different storage location. Databases of one
repository are placed in one directory. Queries and the schema are unchanged,
while preparation and cleanup can find related databases without scanning the
whole cache. The default path changes, so existing databases need a migration.

### One database per repository

Source-derived rows would be stored once per content hash, with a separate
table mapping each work tree and path to its content. A branch switch would
mostly rewrite that mapping, and worktrees would share storage.

This changes most of the project's contracts:

- Every query, including user-written `mzci sql`, must select a work tree.
- FTS results include content that the current work tree does not contain and
  must be filtered.
- Extraction depends on more than content. Language detection uses the path,
  and RSpec entries require a `_spec.rb` name, so a content hash alone is not a
  sufficient key.
- Unreferenced content needs garbage collection, including after a worktree is
  removed.
- Worktrees contend for one writer lock.

### Shared extraction cache

Per-worktree databases could share cached parser output. The database would
still have to be written, and writing is a large part of the total cost, so
this adds an artifact without addressing the main expense.

## Proposed direction

Keep one database per work tree, group the databases by project, and complete
the existing model.

### 1. Make moving an index cheap

Implemented in
[pull request #10](https://github.com/katsyoshi/manazashi/pull/10). On Rails,
switching back 100 commits changes 264 files. On a 4 vCPU VM, `update` took
9.47 seconds before that change, longer than a full rebuild of about 6–8
seconds, and 2.79 seconds after it.

Branch switches and worktree preparation both use this path, so neither needs a
separate algorithm.

### 2. Make staleness visible in queries

When the indexed revision differs from the current HEAD, query commands write a
warning to stderr that names `update`. Standard output and its JSON contract do
not change.

The check compares revisions only. Detecting uncommitted changes needs a scan
of the work tree, which belongs in `status`.

Queries do not update the index automatically. That would give read commands
unpredictable latency, make them wait for locks, and require write access.

### 3. Group default databases by project

Implemented. The default path is:

```text
<cache-dir>/<project-hash>/<root-hash>.sqlite
```

`<cache-dir>` is selected as it is today. `<root-hash>` is unchanged.
`<project-hash>` uses the same hash over the absolute path of the Git common
directory, as reported by `git rev-parse --git-common-dir`. The lock and
operation log stay next to their database.

| Root | Project |
| --- | --- |
| Main work tree and its linked worktrees | Shared |
| Subdirectory passed as an explicit root | Same project, separate database |
| Worktrees of one bare repository | Shared |
| Separate clone of the same remote | Separate |
| Submodule | Separate from its parent repository |
| Directory outside Git | None; keeps the flat path |

A remote URL is not used as the identity. It can be missing or change, and it
would group independent clones that have different local commits.

An explicit `--db` and a project `db` setting keep their precedence and are not
moved.

#### Existing databases

The previous flat path is a fallback for databases created by earlier versions:

1. If a database exists at the new path, use it.
2. Otherwise, query commands read the flat path if a database exists there.
   They never move files.
3. `update` and `rebuild` hold the locks of both paths, move the existing
   database and its operation log to the new path, and then continue. The move
   is a rename within the cache directory, so it does not copy the database.
   A database is moved only if its recorded root matches the current root and
   no SQLite sidecar shows that another program is using it.

`path` prints the database that queries would read, which is the flat path until
the database is moved. `init` leaves a database at the flat path in place. If an
earlier version is updating the flat database, `update` and `rebuild` skip.

If another `update` or `rebuild` is skipped during the move, it can create the
new operation log first. The previous log then stays at the flat path, because
logs are not merged.

An earlier version does not know the new path. After a move, it reports a
missing index, or creates another one at the flat path. The new path always
wins, so such a leftover is ignored but takes up space.

Moving the main repository changes the common directory path and therefore the
project, just as moving a checkout changes the default path today.

### 4. Move worktree preparation into the CLI

Add a `prepare` command that makes the default index available for a work tree,
replacing the logic in `prepare-index.sh`:

1. If the database exists, leave it unchanged and report `existing`.
2. Otherwise copy a compatible sibling worktree's database into a private
   temporary file, update it for this work tree, and report `adopted`.
3. If no sibling is usable, rebuild and report `rebuilt`.

Siblings are the databases in the same project directory whose recorded root is
a current worktree of the repository. A database for a subdirectory root is not
a sibling of one for a whole work tree. When several are usable, prefer the one
whose indexed revision has the fewest changed paths, since that determines the
cost of the update.

The command keeps the helper's guarantees: it never modifies a sibling's
database, never replaces an existing or concurrently created one, and publishes
only a completed snapshot. The skill would then call this command.

## When to reconsider a shared database

Reconsider one database per repository if concurrent worktrees of large
repositories make storage a practical problem. The Rust repository's index is
about 900 MB, so ten worktrees would need about 9 GB.

The project directory gives such a database a natural location. The change
should be designed together with the decision about how much source text the
database stores, because both change the schema and require a rebuild.

## Non-goals

- Querying several branches or worktrees at once
- Keeping an index for a branch that is not checked out
- Installing Git hooks automatically
- Removing databases that belong to deleted worktrees

## Open Questions

- Whether `prepare` is the right name, and whether `update` should instead
  create a missing index itself.
- When the fallback to the flat path can be removed.
- Whether the staleness warning should be on by default, and how callers that
  treat any stderr output as failure should disable it.
- Whether `update` should switch to a full rebuild when most files changed.
- Whether databases of deleted worktrees need a cleanup command.
