# Review change impact

```sh
mzci impact --summary RunTask
mzci impact --language go --limit 100 RunTask
mzci impact --path worker --format json RunTask
```

See the [interface and counting rules](../DESIGNS/impact.md). Use a limit
of 1–10000 candidate lines. JSON returns summary, definitions and files
with hits. With --summary it returns only the summary object.

Candidate files include likely tests. Test hints use directory names
(test, tests, spec, __tests__) and filename conventions such as _test.go,
_spec.rb, test_*.py, .test.js and *Test.java. They do not measure coverage.
Enclosing symbols count distinct (path, line, kind, name) tuples for the
innermost indexed range per hit. Lines outside indexed ranges still count.

Comments, literals and unrelated names can match. Dynamic dispatch and
aliases may escape detection. Check truncated and ambiguous before relying
on counts. A path filter also narrows the definitions used for ambiguity.

## Method and function calls

```sh
mzci impact --calls --language ruby 'save!'
mzci impact --calls --summary 'valid?'
mzci impact --calls --language go --format json Run
mzci impact --calls --language rust println
```

Use the unqualified name (omit the Rust macro bang). Without a language
filter, --calls searches Ruby, Rust and Go. Rebuild pre-v5 indexes once.
Rebuild and update collect sites while parsing definitions. Queries read
the indexed snapshot. The limit counts matching lines. In this mode, call_sites
counts individual syntactic calls, including multiple sites per line and
calls on definition lines. Check incomplete_files for partial parses.

Ruby matches Tree-sitter call nodes including safe navigation, explicit
parentheses, calls with arguments, bare save! and valid?, and executable
interpolation. Plain bare identifiers such as save can be local variables
and are omitted. Dynamic send targets, implicit setters and operator syntax
are outside this query. Both instance and singleton definitions can match.

Go includes selector and generic calls. Type conversions and calls through
indexed function values may look like named calls. The parsers do not resolve
receiver types or dynamic dispatch. Use default impact for broader evidence.

Rust includes named calls, path-qualified calls, method calls, macro
invocations and identifiers in derive lists. Name matches may include
different kinds. Macro bodies and arguments are opaque token trees.

## Structural queries

Use `mzci sql` to inspect syntax facts directly. The following queries use
the same snapshot as impact.

```sql
select f.path, r.source, r.kind, r.target, r.line
from relations r join files f on f.id = r.file_id
where r.target = 'ApplicationRecord' limit 20;

select path, line, text from ruby_declarations
where name = 'define_method' limit 20;

select f.path, c.line, c.column, c.receiver, c.name
from calls c join files f on f.id = c.file_id
where c.kind = 'macro' and c.name = 'trace' limit 20;
```

Ruby relations cover explicit constant parents and constant arguments to
include, prepend and extend in class or module bodies. Method bodies and
nested blocks do not contribute mixin relations. Rust records positive
trait impls. Names retain local spelling. A receiver may be NULL when
implicit or longer than 256 UTF-8 bytes. The ruby_declarations view selects
common DSL names and returns the source line, without generating definitions.
