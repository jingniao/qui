-- The Agent reports Hello.nginx_core_supported when it can install and run the
-- qui-built Nginx Reality SNI guard core.
ALTER TABLE nodes ADD COLUMN nginx_core_supported INTEGER NOT NULL DEFAULT 0 CHECK(nginx_core_supported IN (0,1));
-- Admit the nginx core in the core install and removal tasks, preserving every row.
CREATE TEMP TABLE nginx_core_update_tasks AS SELECT * FROM core_update_tasks;
CREATE TEMP TABLE nginx_core_remove_tasks AS SELECT * FROM core_remove_tasks;
DROP TABLE core_update_tasks;
DROP TABLE core_remove_tasks;
CREATE TABLE "core_update_tasks" (
  id TEXT PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES nodes(id),
  baseline_revision INTEGER NOT NULL REFERENCES config_revisions(id),
  release_id TEXT REFERENCES release_catalogue(id),
  component TEXT NOT NULL CHECK(component IN ('xray','sing-box','gost','nginx')),
  version TEXT NOT NULL,
  url TEXT NOT NULL,
  sha256 TEXT NOT NULL CHECK(length(sha256)=64),
  sequence INTEGER NOT NULL CHECK(sequence>0),
  status TEXT NOT NULL CHECK(status IN ('queued','running','success','rolled_back','rejected','failed_closed','cleared','superseded')),
  command_id TEXT NOT NULL UNIQUE,
  created_by TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  result_json BLOB,
  adding INTEGER NOT NULL DEFAULT 0 CHECK(adding IN (0,1))
);
INSERT INTO core_update_tasks SELECT * FROM nginx_core_update_tasks;
DROP TABLE nginx_core_update_tasks;
CREATE TABLE "core_remove_tasks" (
 id TEXT PRIMARY KEY, node_id TEXT NOT NULL REFERENCES nodes(id),
 component TEXT NOT NULL CHECK(component IN ('xray','sing-box','gost','nginx')),
 revision INTEGER NOT NULL REFERENCES config_revisions(id),
 status TEXT NOT NULL CHECK(status IN ('queued','running','success','rejected','unconfirmed')),
 code TEXT NOT NULL DEFAULT '', result_json BLOB,
 created_by TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
INSERT INTO core_remove_tasks SELECT * FROM nginx_core_remove_tasks;
DROP TABLE nginx_core_remove_tasks;
CREATE UNIQUE INDEX core_update_active_component ON core_update_tasks(node_id,component) WHERE status IN ('queued','running');
CREATE UNIQUE INDEX core_remove_active_component ON core_remove_tasks(node_id,component) WHERE status IN ('queued','running');
