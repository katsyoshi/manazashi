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
- After a branch switch, the database keeps the previous contents until
  `update` runs. The README offers optional Git hooks that do this.
- `update` compares the indexed revision with the current one and refreshes
  changed files in place.
- `status` reports whether the index is stale. Query commands do not.
- `update --adopt` accepts a database from another checkout.
- The skill's `prepare-index.sh` creates a missing index for a worktree. It
  copies a sibling worktree's database, updates the copy with `--adopt`, and
  falls back to `rebuild`. CLI users without the skill do not get this.

A project configuration that selects one absolute database path makes all
worktrees compete for the same database.

## Options considered

### One database per work tree, moved by content difference

This extends the current design. Queries, the public schema, locking, and
`mzci sql` stay unchanged, and worktrees cannot affect each other. The cost is
that worktrees store mostly identical data.

### One database per branch

Returning to a branch would be fast, but storage grows with the number of
branches, most of which are rarely visited. A branch name does not describe
uncommitted changes, a detached HEAD, or a branch that has moved.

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

Keep one database per work tree and complete the existing model.

### 1. Make moving an index cheap

Implemented separately in
[pull request #10](https://github.com/katsyoshi/manazashi/pull/10). On Rails,
switching back 100 commits changes 264 files. On a 4 vCPU VM, `update` took
9.47 seconds before that change, longer than a full rebuild of about 6–8
seconds, and 2.79 seconds after it.

Branch switches and worktree preparation both use this path, so neither needs a
separate algorithm.

### 2. Move worktree preparation into the CLI

Add a command that makes the default index available for a work tree, replacing
the logic in `prepare-index.sh`:

1. If the database exists, leave it unchanged and report `existing`.
2. Otherwise copy a compatible sibling worktree's database into a private
   temporary file, update it for this work tree, and report `adopted`.
3. If no sibling is usable, rebuild and report `rebuilt`.

The command keeps the helper's guarantees: it never modifies a sibling's
database, never replaces an existing or concurrently created one, and publishes
only a completed snapshot. The skill would then call this command.

When several siblings are usable, prefer the one whose indexed revision has the
fewest changed paths, since that determines the cost of the update.

### 3. Make staleness visible in queries

When the indexed revision differs from the current HEAD, query commands write a
warning to stderr that names `update`. Standard output and its JSON contract do
not change.

The check compares revisions only. Detecting uncommitted changes needs a scan
of the work tree, which belongs in `status`.

Queries do not update the index automatically. That would give read commands
unpredictable latency, make them wait for locks, and require write access.

## When to reconsider a shared database

Reconsider one database per repository if concurrent worktrees of large
repositories make storage a practical problem. The Rust repository's index is
about 900 MB, so ten worktrees would need about 9 GB.

That change should be designed together with the decision about how much source
text the database stores, because both change the schema and require a rebuild.

## Non-goals

- Querying several branches or worktrees at once
- Keeping an index for a branch that is not checked out
- Installing Git hooks automatically
- Removing databases that belong to deleted worktrees

## Open Questions

- What the preparation command should be called, and whether `update` should
  instead create a missing index itself.
- Whether the staleness warning should be on by default, and how callers that
  treat any stderr output as failure should disable it.
- Whether `update` should switch to a full rebuild when most files changed.
- How to report worktrees that share one configured database path.
- Whether databases of deleted worktrees need a cleanup command.
- Whether metadata should record the revision read before scanning. It is
  currently read afterwards, so a commit or branch switch during indexing can
  label older contents with a newer revision.
