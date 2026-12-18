with hits as (
  select f.path, f.language, c.file_id, c.line, count(*) as sites
  from calls c join files f on f.id = c.file_id
  where %s and c.name = %s
  group by c.file_id, c.line
  order by f.path, c.line
  limit %d
)
select hits.path, hits.language, hits.line, hits.sites, l.text
from hits join lines l on l.file_id = hits.file_id and l.line = hits.line
order by hits.path, hits.line;
