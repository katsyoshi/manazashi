# Location-only navigation

Use `-q` on defs, outline and refs for a first pass before reading source.
Keep the usual filters, ordering and limits. Reject --details and JSON
with -q. Existing invocations keep their output contracts.

- defs prints path|line|kind|name, outline prints line|kind|name.
- refs prints definitions as path|line|kind|name under "definitions" and
  candidate line numbers grouped as path|line,line,... under "candidates".
  Omit empty sections. No matches produce no output.
- This is display text. Use JSON for lossless parsing of unusual names.
  Signatures, snippets and query metadata remain available without -q.
  Candidates are lexical matches, not resolved calls.
