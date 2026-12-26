package sqlite_test

import "testing"

func TestSQLiteAtomicConfiguration(t *testing.T) {
	db := openTestDB(t)

	if err := db.UpdateConfig(map[string]string{"ai.api_key": "k1", "ai.model": "gpt-4o"}, nil); err != nil {
		t.Fatal(err)
	}
	cfg, err := db.ListConfigByPrefix("ai.")
	if err != nil {
		t.Fatal(err)
	}
	if cfg["ai.api_key"] != "k1" || cfg["ai.model"] != "gpt-4o" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	if err := db.UpdateConfig(map[string]string{"ai.model": "gpt-4.1"}, []string{"ai.api_key"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = db.ListConfigByPrefix("ai.")
	if err != nil {
		t.Fatal(err)
	}
	if cfg["ai.api_key"] != "" || cfg["ai.model"] != "gpt-4.1" {
		t.Fatalf("unexpected updated config: %+v", cfg)
	}
}
