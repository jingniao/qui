ALTER TABLE nodes ADD COLUMN outbound_source_mode TEXT NOT NULL DEFAULT 'all' CHECK(outbound_source_mode IN ('all','only_listed','except_listed'));
ALTER TABLE nodes ADD COLUMN outbound_source_list_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE nodes ADD COLUMN host_source_mode TEXT NOT NULL DEFAULT 'all' CHECK(host_source_mode IN ('all','only_listed','except_listed'));
ALTER TABLE nodes ADD COLUMN host_source_list_json TEXT NOT NULL DEFAULT '{}';
