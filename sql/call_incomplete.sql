select count(*) as count from files f
where %s and f.calls_incomplete = 1
and exists (select 1 from lines where file_id = f.id and instr(text, %s) > 0);
