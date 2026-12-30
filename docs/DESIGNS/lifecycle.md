# Index lifecycle

## Operations

The lifecycle separates project setup, full replacement, and incremental
refresh:

- `init` creates project configuration and an empty schema/metadata database.
  It does not index source. See [`init`](../COMMANDS/init.md).
- `rebuild` constructs a complete database from current Git-tracked files in a
  temporary file and renames it over the target only after success.
- `update` requires an existing compatible database and changes it inside one
  SQLite `begin immediate` transaction.

`rebuild` is the recovery path after schema changes and indexing-configuration
changes. `update` is the normal refresh path after source changes. Renames are
represented as deletion plus addition.

`update` checks only files that may differ from the index: paths changed between
the indexed and current revisions, paths dirty now, and paths dirty when the
index was last written (`vcs_dirty_paths` in `meta`). The last group is needed
because a reverted file is clean in Git while the index still holds its dirty
contents. The list also records the root, revision, dirty state, and dirty hash
it describes, because an older version can update the index without refreshing
the list. When the list is missing, unusable, or does not match the other
metadata, `update` compares the content hash of every tracked file instead.

The list also records the location of the root within its work tree, as reported
by `git rev-parse --show-prefix`. A revision diff cannot tell which files an
index of another subdirectory lacks, so adopting such an index also checks every
tracked file. Sibling worktrees with the same relative root stay incremental.

Metadata describes the revision read before scanning. If HEAD moved by the time
indexing finishes, files may come from either revision. The index is then
recorded as dirty with an unknown dirty hash, so `status` reports it as stale
and the next `update` checks every tracked file. A HEAD that moves away and
returns to the same revision within one operation is not detected by itself.

Files can also change while HEAD stays in place. After hashing the work tree,
`rebuild` and `update` compare the indexed contents with the current contents of
dirty files and of files modified since they were read. If any differ, the index
is recorded as dirty with an unknown dirty hash, and the next `update` checks
those files. Modification is detected from size, modification time, and file
identity. An edit that is reverted without changing them is not detected.

## Update compatibility

Before modifying an existing database, `update` compares stored metadata with
the current request. A rebuild is required when any of these identities differ:

- schema version
- file source
- content hash algorithm
- FTS5 availability
- maximum source size
- ignored directory names
- source-encoding fallback list

A database from another checkout or an unknown Git history is rejected by
default. `update --adopt` permits those ownership/history cases only; it does
not bypass schema or indexing-configuration incompatibility.

See [Worktrees and branches](worktrees-and-branches.md) for the proposed
handling of branch switches and sibling worktrees.

## Locking and readers

`init`, `rebuild`, and `update` coordinate through `<index-db>.lock`. The lock
records operation, repository root, process ID, and start time.

When `rebuild` or `update` finds an active lock, it skips successfully. JSON
reports `skipped: true` and `reason: "locked"`; text output writes a notice to
stderr. `init` treats failure to acquire its lock as an error.

Query commands continue reading the previous database while a lock is active
and emit a warning to stderr. If no previous database exists, queries fail.
A lock is removed as stale only when it has a valid local PID that can be
confirmed as no longer running. Malformed or unverifiable locks are retained.

## Metadata, status, and logs

Every successful database construction or refresh updates `meta` and the five
component rows: `files`, `lines`, `symbols`, `metrics`, and `fts`. Component
statuses are `ready`, `disabled`, or `unavailable`; the current implementation
uses `unavailable` when FTS5 cannot be created.

`status` combines completed database metadata, current Git state, and lock
state. It reports whether normal update, adoption, or rebuild is required.

Database-creating `init` operations and `rebuild`/`update` attempts that reach
resolved root and database paths are written to `<index-db>.logs.sqlite` as
`succeeded`, `failed`, or `skipped`.
Config-only `init --force` against an existing database is not logged. Log
failures produce warnings but do not change the indexing result. The newest
1,000 rows are retained.

## Failure behavior

- A failed rebuild leaves the previously installed database in place.
- A failed update rolls back its SQLite transaction.
- A failed initial database creation restores or removes the configuration as
  specified by the `init` contract.
- Temporary database files and SQLite sidecars are cleaned up on the normal
  error paths.

## Open Questions

- Whether all index-changing commands should use identical lock-conflict exit
  behavior; `init` currently differs from `rebuild` and `update`.
- Whether status should expose more detail about an incompatible or partially
  damaged database than the current blocker fields.
