with hits(idx, path, line) as (values %s),
ranked as (
  select hits.idx, symbols.name, symbols.line, symbols.kind,
    row_number() over (
      partition by hits.idx
      order by symbols.end_line - symbols.line, symbols.line desc,
               symbols.column desc, symbols.name, symbols.kind
    ) as rank
  from hits join symbols on symbols.path = hits.path
    and hits.line between symbols.line and symbols.end_line
)
select idx, name, line, kind from ranked where rank = 1;
