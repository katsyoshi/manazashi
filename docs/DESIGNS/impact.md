# Change impact

`mzci impact [--root ROOT|--db DB] [--language LANG] [--path QUERY] [--limit N] [--calls] [--summary] [--format text|json] NAME`

Use the number of distinct files containing candidate references as the
primary measure of review breadth. Count candidate lines, distinct enclosing
symbols and likely test files separately. These counts describe observable
evidence, not failure probability or a transitive dependency graph.

Reuse refs' case-sensitive identifier matching, definition-line exclusions
and sorted order. Include all matching definitions and flag ambiguous names.
Report counts over the first N candidate lines (default 50), with an explicit
truncation flag from one additional match. Filters apply to both definitions
and candidates. Group evidence by path, keeping line numbers, trimmed source
and the narrowest available enclosing symbol. Missing ranges stay unknown.
No schema change or new index required.
Use --summary to omit all evidence rows while keeping the same counts.

## Syntax-based calls

Add `--calls` to select Ruby and Go call syntax by exact unqualified name.
Parse only matching indexed snapshots in bounded batches. Apply the line
limit after parsing. Count individual sites even on shared lines and keep
calls on definition lines. Include singleton method definitions by suffix.
Expose incomplete parses and reject unsupported explicit languages. Keep
lexical lookup as the default. No runtime dispatch or type inference.
