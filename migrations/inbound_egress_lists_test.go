package migrations

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"reflect"
	"sort"
	"testing"

	_ "modernc.org/sqlite"
)

// databaseBefore applies every migration older than stop.
func databaseBefore(t *testing.T, stop string) (*sql.DB, []string) {
	t.Helper()
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	if _, err := database.Exec("PRAGMA foreign_keys=ON"); err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(Files, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	var rest []string
	for _, name := range names {
		if name >= stop {
			rest = append(rest, name)
			continue
		}
		data, err := fs.ReadFile(Files, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(string(data)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return database, rest
}

func applyMigrations(t *testing.T, database *sql.DB, names []string) {
	t.Helper()
	for _, name := range names {
		data, err := fs.ReadFile(Files, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(string(data)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func seed0169(t *testing.T, database *sql.DB, extra ...string) {
	t.Helper()
	statements := append([]string{
		"INSERT INTO nodes(id,name,status,created_at) VALUES('n','HK','offline','now')",
		"INSERT INTO service_sets(id,name,builtin,version,enabled,description,created_at,updated_at) VALUES('s','自建流媒体',0,3,1,'desc','t','t')",
		"INSERT INTO service_set_entries(service_id,kind,value) VALUES('s','domain','netflix.com'),('s','suffix','nflxvideo.net')",
		"INSERT INTO service_set_sources(id,service_id,url,format,behavior,position,last_status,entry_count,encrypted_cache,created_at,updated_at) VALUES('src','s','https://example.test/list.yaml','yaml','domain',0,'ok',7,x'0102','t','t')",
		`UPDATE nodes SET outbound_source_ip='192.0.2.8',outbound_source_mode='only_listed',outbound_source_list_json='{"domains":["a.com"],"suffixes":[],"keywords":[],"cidrs":[],"serviceIds":["s","missing"]}' WHERE id='n'`,
	}, extra...)
	for _, statement := range statements {
		if _, err := database.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
}

func copiedSet(t *testing.T, database *sql.DB) (id, name string) {
	t.Helper()
	var listJSON string
	if err := database.QueryRow("SELECT outbound_source_list_json FROM nodes WHERE id='n'").Scan(&listJSON); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Domains    []string `json:"domains"`
		ServiceIDs []string `json:"serviceIds"`
	}
	if err := json.Unmarshal([]byte(listJSON), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.ServiceIDs) != 2 || list.ServiceIDs[0] == "s" || list.ServiceIDs[1] != "missing" || !reflect.DeepEqual(list.Domains, []string{"a.com"}) {
		t.Fatalf("list not repointed in order: %s", listJSON)
	}
	id = list.ServiceIDs[0]
	if err := database.QueryRow("SELECT name FROM service_sets WHERE id=?", id).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return id, name
}

func TestMigration0170CopiesReferencedServiceSets(t *testing.T) {
	database, rest := databaseBefore(t, "0170")
	defer database.Close()
	seed0169(t, database)
	applyMigrations(t, database, rest)

	id, name := copiedSet(t, database)
	if name != "自建流媒体（出口名单）" {
		t.Fatalf("copy name %q", name)
	}
	var purpose, description string
	var builtin, version, enabled int
	if err := database.QueryRow("SELECT purpose,builtin,version,enabled,description FROM service_sets WHERE id=?", id).Scan(&purpose, &builtin, &version, &enabled, &description); err != nil {
		t.Fatal(err)
	}
	if purpose != "egress_list" || builtin != 0 || version != 3 || enabled != 1 || description != "desc" {
		t.Fatalf("copy row %s %d %d %d %s", purpose, builtin, version, enabled, description)
	}
	entries := func(service string) []string {
		rows, err := database.Query("SELECT kind||':'||value FROM service_set_entries WHERE service_id=? ORDER BY kind,value", service)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	if !reflect.DeepEqual(entries(id), entries("s")) || len(entries("s")) != 2 {
		t.Fatalf("entries %v vs %v", entries(id), entries("s"))
	}
	var srcID, url string
	var cache []byte
	var count int
	if err := database.QueryRow("SELECT id,url,encrypted_cache,entry_count FROM service_set_sources WHERE service_id=?", id).Scan(&srcID, &url, &cache, &count); err != nil {
		t.Fatal(err)
	}
	if srcID == "src" || url != "https://example.test/list.yaml" || string(cache) != "\x01\x02" || count != 7 {
		t.Fatalf("source copy %s %s %x %d", srcID, url, cache, count)
	}
	if err := database.QueryRow("SELECT purpose FROM service_sets WHERE id='s'").Scan(&purpose); err != nil || purpose != "routing" {
		t.Fatalf("original purpose %q %v", purpose, err)
	}
	var inboundMode, inboundList string
	if _, err := database.Exec("INSERT INTO inbounds(id,name,node_id,protocol,listen,port,enabled,subscription_visible,internal_relay,default_outbound,allowed_users_json,encrypted_settings,created_at) VALUES('i','in','n','socks5','0.0.0.0',1080,1,1,0,'direct','[]',x'00','now')"); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow("SELECT egress_source_mode,egress_source_list_json FROM inbounds WHERE id='i'").Scan(&inboundMode, &inboundList); err != nil || inboundMode != "all" || inboundList != "{}" {
		t.Fatalf("inbound defaults %q %q %v", inboundMode, inboundList, err)
	}
}

func TestMigration0170NameCollision(t *testing.T) {
	database, rest := databaseBefore(t, "0170")
	defer database.Close()
	seed0169(t, database, "INSERT INTO service_sets(id,name,builtin,version,enabled,description,created_at,updated_at) VALUES('taken','自建流媒体（出口名单）',0,1,1,'','t','t')")
	applyMigrations(t, database, rest)
	id, name := copiedSet(t, database)
	if want := "自建流媒体（出口名单 " + id[:6] + "）"; name != want {
		t.Fatalf("copy name %q, want %q", name, want)
	}
}
