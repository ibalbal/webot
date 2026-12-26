package sqlite

import (
	"database/sql"
	"io/fs"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// System SQLite on the deployment host is older than the embedded driver.
// Unsupported SQL in a stored trigger breaks even SELECTs on other tables.
func TestWorkflowSchemaReaderCompatibility(t *testing.T) {
	migrations, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	p, err := goose.NewProvider(goose.DialectSQLite3, conn, migrations)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err = p.UpTo(ctx, 9); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(`INSERT INTO users(id,username,role,created_at) VALUES ('u','u','member',1);
 INSERT INTO bots(id,user_id) VALUES ('b','u');
 INSERT INTO workflows(id,user_id,bot_id,draft,created_at,updated_at) VALUES ('wf','u','b','{"name":"keep"}',1,1)`); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if _, err = p.UpTo(ctx, 10); err != nil {
			t.Fatal(err)
		}
		var draft, trigger string
		if err = conn.QueryRow("SELECT draft FROM workflows WHERE id='wf'").Scan(&draft); err != nil || draft != `{"name":"keep"}` {
			t.Fatalf("draft changed: %q %v", draft, err)
		}
		if err = conn.QueryRow("SELECT sql FROM sqlite_master WHERE type='trigger' AND name='workflow_enqueue'").Scan(&trigger); err != nil || !strings.Contains(trigger, "json_extract(n.value") {
			t.Fatalf("missing compatible trigger: %v", err)
		}
		var count int
		if err = conn.QueryRow("SELECT count(*) FROM sqlite_master WHERE sql LIKE '%->%' AND type IN ('trigger','view')").Scan(&count); err != nil || count != 0 {
			t.Fatalf("persistent SQL with unsupported JSON operators: %d, %v", count, err)
		}
		if i == 0 {
			if _, err = p.DownTo(ctx, 9); err != nil {
				t.Fatal(err)
			}
		}
	}
}
