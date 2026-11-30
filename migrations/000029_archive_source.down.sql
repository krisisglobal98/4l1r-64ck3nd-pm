DELETE FROM pm.code_prefix WHERE code IN ('archive_source', 'archive_source_map');
DROP TABLE pm.archive_source_map;
DROP TABLE pm.archive_source;
