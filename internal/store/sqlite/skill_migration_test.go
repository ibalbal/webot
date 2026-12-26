package sqlite

import (
	"database/sql"
	"errors"
	"io/fs"
	"testing"

	"github.com/openilink/openilink-hub/internal/store"
	"github.com/pressly/goose/v3"
)

// Start with a real, populated pre-ownership schema. An override on another
// user's bot must never copy a saved HTTP credential into that user's account.
func TestSkillOwnershipUpgrade(t *testing.T) {
	migrations, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, extraUsers, owner string }{
		{"first administrator", `('latest','latest','superadmin',4),('admin','admin','admin',2)`, "admin"},
		{"only user", "", "member"},
		{"ambiguous ownership", `('other','other','member',2)`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetMaxOpenConns(1)
			exec := func(q string) {
				t.Helper()
				if _, err := conn.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			exec("PRAGMA foreign_keys=ON")
			provider, err := goose.NewProvider(goose.DialectSQLite3, conn, migrations)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := provider.UpTo(t.Context(), 3); err != nil {
				t.Fatal(err)
			}
			exec(`INSERT INTO users(id,username,role,created_at) VALUES ('member','member','member',1)`)
			if tc.extraUsers != "" {
				exec(`INSERT INTO users(id,username,role,created_at) VALUES ` + tc.extraUsers)
			}
			exec(`INSERT INTO bots(id,user_id) SELECT 'bot-' || id, id FROM users;
                INSERT INTO skills(id,slug,name,skill_type,config_json) VALUES
                  ('private','order','查询','http','{"secret":"legacy-key"}'),
                  ('builtin-ai-chat','ai-chat','AI','builtin','{}');
                INSERT INTO bot_skills(bot_id,skill_id,enabled) SELECT b.id,s.id,0 FROM bots b,skills s;
                INSERT INTO redemption_codes(id,code,bot_id,reward_type,reward_value)
                VALUES ('all','GLOBAL','','points',1), ('local','LOCAL','bot-member','points',1);`)
			if err := runMigrations(conn); err != nil {
				t.Fatal(err)
			}
			db := &DB{DB: conn, clock: store.RealClock{}}
			if err := db.SeedBuiltinSkills(); err != nil {
				t.Fatal(err)
			}
			var gotOwner, config string
			if err := conn.QueryRow("SELECT coalesce(owner_id,''),config_json FROM skills WHERE id='private'").Scan(&gotOwner, &config); err != nil || gotOwner != tc.owner || config != `{"secret":"legacy-key"}` {
				t.Fatalf("legacy skill not preserved (owner %q): %v", gotOwner, err)
			}
			for _, user := range []string{"member", "admin", "other", "latest"} {
				_, err := db.GetSkill(user, "private")
				if user == tc.owner && err != nil || user != tc.owner && !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("unexpected visibility for %q: %v", user, err)
				}
			}
			var badLinks, retained int
			if err := conn.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&badLinks); err != nil || badLinks != 0 {
				t.Fatalf("bad foreign keys: %d, %v", badLinks, err)
			}
			if err := conn.QueryRow(`SELECT COUNT(*) FROM bot_skills WHERE skill_id='private'`).Scan(&retained); err != nil || (tc.owner == "" && retained != 0) || (tc.owner != "" && retained != 1) {
				t.Fatalf("retained private overrides: %d, %v", retained, err)
			}
			for _, id := range []string{"member", tc.owner} {
				if id == "" {
					continue
				}
				effective, err := db.ListEffectiveBotSkills("bot-" + id)
				if err != nil {
					t.Fatal(err)
				}
				seen := map[string]bool{}
				for _, sk := range effective {
					seen[sk.ID] = sk.HasOverride && !sk.Enabled
				}
				if !seen["builtin-ai-chat"] || seen["private"] != (id == tc.owner) {
					t.Fatalf("unexpected overrides for %s: %v", id, seen)
				}
			}
			for code, want := range map[string]string{"all": tc.owner, "local": "member"} {
				if err := conn.QueryRow("SELECT coalesce(owner_id,'') FROM redemption_codes WHERE id=?", code).Scan(&gotOwner); err != nil || gotOwner != want {
					t.Fatalf("%s owner %q, want %q: %v", code, gotOwner, want, err)
				}
			}
		})
	}
}
