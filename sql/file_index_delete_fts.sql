delete from files_fts where path in (select path from stale_paths);
delete from symbols_fts where path in (select path from stale_paths);
