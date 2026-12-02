ALTER TABLE inbounds ADD COLUMN egress_source_mode TEXT NOT NULL DEFAULT 'all' CHECK(egress_source_mode IN ('all','only_listed','except_listed'));
ALTER TABLE inbounds ADD COLUMN egress_source_list_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE service_sets ADD COLUMN purpose TEXT NOT NULL DEFAULT 'routing' CHECK(purpose IN ('routing','egress_list'));

-- Every rule set a v1.14.0 core outbound list references gets an egress_list
-- copy, and the list is repointed to it, so the list keeps matching the same
-- entries while routing and egress lists no longer share rule sets.
CREATE TEMP TABLE egress_service_copy(old_id TEXT PRIMARY KEY, new_id TEXT NOT NULL);
INSERT INTO egress_service_copy(old_id,new_id)
SELECT old_id, lower(hex(randomblob(16))) FROM (
  SELECT DISTINCT j.value AS old_id
  FROM nodes n, json_each(n.outbound_source_list_json,'$.serviceIds') j
  WHERE j.value IN (SELECT id FROM service_sets)
);
INSERT INTO service_sets(id,name,builtin,version,enabled,description,created_at,updated_at,folder_id,purpose)
SELECT m.new_id,
  CASE WHEN EXISTS(SELECT 1 FROM service_sets x WHERE x.name = s.name || '（出口名单）')
    THEN s.name || '（出口名单 ' || substr(m.new_id,1,6) || '）'
    ELSE s.name || '（出口名单）' END,
  0, s.version, s.enabled, s.description,
  strftime('%Y-%m-%dT%H:%M:%SZ','now'), strftime('%Y-%m-%dT%H:%M:%SZ','now'),
  s.folder_id, 'egress_list'
FROM egress_service_copy m JOIN service_sets s ON s.id = m.old_id;
INSERT INTO service_set_entries(service_id,kind,value)
SELECT m.new_id, e.kind, e.value
FROM service_set_entries e JOIN egress_service_copy m ON m.old_id = e.service_id
ORDER BY e.id;
INSERT INTO service_set_sources(id,service_id,url,format,behavior,interval_seconds,position,last_status,last_error_code,last_fetch_at,last_success_at,entry_count,skipped_count,encrypted_cache,created_at,updated_at,xray_url,xray_tag)
SELECT lower(hex(randomblob(16))), m.new_id, s.url, s.format, s.behavior, s.interval_seconds, s.position, s.last_status, s.last_error_code, s.last_fetch_at, s.last_success_at, s.entry_count, s.skipped_count, s.encrypted_cache, s.created_at, s.updated_at, s.xray_url, s.xray_tag
FROM service_set_sources s JOIN egress_service_copy m ON m.old_id = s.service_id;
UPDATE nodes SET outbound_source_list_json = json_set(outbound_source_list_json, '$.serviceIds', json((
  SELECT json_group_array(v) FROM (
    SELECT coalesce(m.new_id, j.value) AS v
    FROM json_each(nodes.outbound_source_list_json,'$.serviceIds') j
    LEFT JOIN egress_service_copy m ON m.old_id = j.value
    ORDER BY j.key
  )
)))
WHERE EXISTS(
  SELECT 1 FROM json_each(nodes.outbound_source_list_json,'$.serviceIds') j
  JOIN egress_service_copy m ON m.old_id = j.value
);
DROP TABLE egress_service_copy;
