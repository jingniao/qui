CREATE TABLE service_set_folders (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE
);
ALTER TABLE service_sets ADD COLUMN folder_id TEXT REFERENCES service_set_folders(id);
CREATE INDEX service_sets_folder ON service_sets(folder_id);
