# Documentation

The repository `README.md` is the installation and basic usage guide. This
directory provides detailed command references and cross-cutting design
documents.

## Logo

- [Logo and variants](logo.md): primary artwork, alternate wordmarks, and usage

## Benchmarks

- [Reference benchmarks](benchmark.md): point-in-time measurements against
  real-world repositories

## Command references

Setup and mutation:

- [`init`](COMMANDS/init.md)
- [`rebuild`](COMMANDS/rebuild.md)
- [`update`](COMMANDS/update.md)

Navigation and composition:

- [`defs`](COMMANDS/defs.md)
- [`outline`](COMMANDS/outline.md)
- [`refs`](COMMANDS/refs.md)
- [`impact`](COMMANDS/impact.md)
- [`files`](COMMANDS/files.md)
- [`show`](COMMANDS/show.md)
- [`sql`](COMMANDS/sql.md)

Inspection:

- [`status`](COMMANDS/status.md)
- [`stats`](COMMANDS/stats.md)
- [`metrics`](COMMANDS/metrics.md)
- [`schema`](COMMANDS/schema.md)
- [`logs`](COMMANDS/logs.md)

Utilities:

- [`help`](COMMANDS/help.md)
- [`version`](COMMANDS/version.md)
- [`path`](COMMANDS/path.md)

Command references describe a subcommand's public interface, matching rules,
output, and non-goals.

## Design documents

- [Architecture](DESIGNS/architecture.md): goals, boundaries, artifacts, and indexing
  data flow
- [Index lifecycle](DESIGNS/lifecycle.md): initialization, rebuilds, updates, locking,
  compatibility, status, and operation logs
- [Worktrees and branches](DESIGNS/worktrees-and-branches.md): proposal for
  moving one index per work tree between branches and sibling worktrees
- [Configuration](DESIGNS/configuration.md): root and database resolution,
  configuration scopes, defaults, and command-line overrides
- [Storage](DESIGNS/storage.md): storage policy, metadata, optional FTS, and
  data sensitivity
- [Database schema intent](DESIGNS/db_schema.md): responsibilities, invariants,
  and the agent-oriented FTS rationale
- [Symbols](DESIGNS/symbols.md): definition extraction, symbol kinds, and the roles of
  `defs`, `outline`, and `refs`
- [CLI contract](DESIGNS/cli.md): output formats, errors, stable results, and command
  families
- [Navigation output fields](DESIGNS/output-fields.md): minimal default fields
  and `--details`
- [Structured CLI errors](DESIGNS/errors.md): JSON failure envelopes, stable error
  codes, and stderr behavior
- [Project and CLI naming](DESIGNS/naming.md): public names, package layout, and
  migration policy
- [Source text encoding](DESIGNS/text-encoding.md)
- [Terraform support](DESIGNS/terraform.md): file detection, comments, symbols,
  and intentionally deferred HCL parsing

The main body of each document describes the current implementation. An
`Open Questions` section records intentionally deferred decisions; it is not a
promise that the described feature exists.
