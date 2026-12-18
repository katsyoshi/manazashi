delete from calls where file_id in (select id from files where path = %[1]s);
delete from relations where file_id in (select id from files where path = %[1]s);
delete from lines where file_id in (select id from files where path = %[1]s);
delete from symbols where path = %[1]s;
delete from file_metrics where path = %[1]s;
delete from files where path = %[1]s;
