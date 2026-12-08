-- Multi-step operations the panel runs in the background: node policy
-- publication, tunnel application with GOST installation, baseline before an
-- upgrade, and the Nginx guard installation. The browser only reads progress.
CREATE TABLE operation_jobs (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK(kind IN ('node_publish','tunnel_apply','baseline_upgrade','core_install')),
  status TEXT NOT NULL CHECK(status IN ('running','paused','succeeded','finished_with_errors','failed','canceled')),
  input_json TEXT NOT NULL,
  result_json TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL,
  remote_addr TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX operation_jobs_kind_created ON operation_jobs(kind, created_at);
CREATE TABLE operation_job_steps (
  job_id TEXT NOT NULL REFERENCES operation_jobs(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  node_id TEXT NOT NULL,
  node_name TEXT NOT NULL,
  action TEXT NOT NULL CHECK(action IN ('publish_changed','baseline','core_install','agent_update','tunnel_publish')),
  status TEXT NOT NULL CHECK(status IN ('queued','running','waiting','success','unchanged','failed','unconfirmed','not_submitted')),
  input_json TEXT NOT NULL DEFAULT '{}',
  revision INTEGER NOT NULL DEFAULT 0,
  batch_id TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  result_code TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  submitted_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  PRIMARY KEY (job_id, position)
);
