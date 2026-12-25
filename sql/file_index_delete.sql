delete from calls where file_id in (select id from files where path in (select path from stale_paths));
delete from relations where file_id in (select id from files where path in (select path from stale_paths));
delete from lines where file_id in (select id from files where path in (select path from stale_paths));
delete from symbols where path in (select path from stale_paths);
delete from file_metrics where path in (select path from stale_paths);
delete from files where path in (select path from stale_paths);
