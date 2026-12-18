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
```

Use the unqualified name. Without a language filter, --calls searches Ruby
and Go only. It parses indexed source on demand, so existing indexes work
and repeated searches for common names can cost more CPU than lexical lookup.
The limit applies to matching lines after parsing. In this mode, call_sites
counts individual syntactic calls, including multiple sites per line and
calls on definition lines. Check incomplete_files for partial parses.

Ruby matches Tree-sitter call nodes including safe navigation, explicit
parentheses, calls with arguments, bare save! and valid?, and executable
interpolation. Plain bare identifiers such as save can be local variables
and are omitted. Dynamic send targets, implicit setters and operator syntax
are outside this query. Both instance and singleton definitions can match.

Go includes selector and generic calls. Type conversions and calls through
indexed function values may look like named calls. Neither parser resolves
receiver types or dynamic dispatch. Use default impact for broader evidence.
