select f.path, s.line, s.kind, s.name, s.language, s.signature
from symbols s join files f on f.id = s.file_id
where %[1]s and s.kind in ('method', 'function', 'macro')
  and (s.name = %[2]s or (s.language = 'ruby' and
    (substr(s.name, -length(%[2]s)-1) = '.' || %[2]s
     or substr(s.name, -length(%[2]s)-2) = '::' || %[2]s)))
order by f.path, s.line, s.column, s.name;
