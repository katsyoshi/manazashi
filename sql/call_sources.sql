select f.path, f.language,
  (select group_concat(text, char(10))
   from (select text from lines where file_id = f.id order by line)) as source
from files f
where %s and f.path > %s
  and exists (select 1 from lines where file_id = f.id and instr(text, %s) > 0)
order by f.path
limit %d;
