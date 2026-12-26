package sqlite_test

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
)

func TestRouterConfigAtomicGetSetDelete(t *testing.T) {
	db := openTestDB(t)

	// Unconfigured defaults
	cfg, err := db.GetRouterConfig()
	if err != nil {
		t.Fatalf("GetRouterConfig failed: %v", err)
	}
	if cfg.Enabled || cfg.BaseURL != "" || cfg.APIKey != "" || cfg.Model != "" || cfg.TimeoutMs != 0 || cfg.SystemPrompt != "" {
		t.Fatalf("expected empty router config, got %+v", cfg)
	}

	// Keep unrelated ai.* key intact
	if err := db.SetConfig("ai.model", "gpt-4o"); err != nil {
		t.Fatal(err)
	}

	want := &store.RouterConfig{
		Enabled:      true,
		BaseURL:      "http://127.0.0.1:11434/v1",
		APIKey:       "router-secret-12345",
		Model:        "qwen2.5:1.5b",
		TimeoutMs:    3500,
		SystemPrompt: "Route carefully.",
	}
	if err := db.SetRouterConfig(want); err != nil {
		t.Fatalf("SetRouterConfig failed: %v", err)
	}

	got, err := db.GetRouterConfig()
	if err != nil {
		t.Fatalf("GetRouterConfig after set failed: %v", err)
	}
	if *got != *want {
		t.Fatalf("router config mismatch: got %+v want %+v", got, want)
	}

	// Update with empty optional fields clears those keys atomically
	updated := &store.RouterConfig{
		Enabled:   false,
		BaseURL:   "https://router.example/v1",
		APIKey:    "",
		Model:     "qwen-turbo",
		TimeoutMs: 4000,
	}
	if err := db.SetRouterConfig(updated); err != nil {
		t.Fatalf("second SetRouterConfig failed: %v", err)
	}
	got, err = db.GetRouterConfig()
	if err != nil {
		t.Fatal(err)
	}
	if *got != *updated {
		t.Fatalf("updated router config mismatch: got %+v want %+v", got, updated)
	}
	rawKey, err := db.GetConfig(store.RouterConfigKeyAPIKey)
	if err != nil || rawKey != "" {
		t.Fatalf("expected empty api_key key, got %q err=%v", rawKey, err)
	}

	// Delete clears only router.* keys
	if err := db.DeleteRouterConfig(); err != nil {
		t.Fatalf("DeleteRouterConfig failed: %v", err)
	}
	leftover, err := db.ListConfigByPrefix(store.RouterConfigPrefix)
	if err != nil || len(leftover) != 0 {
		t.Fatalf("expected no router.* keys after delete, got %+v err=%v", leftover, err)
	}
	aiModel, err := db.GetConfig("ai.model")
	if err != nil || aiModel != "gpt-4o" {
		t.Fatalf("DeleteRouterConfig affected unrelated ai.model: got %q err=%v", aiModel, err)
	}
}

func TestRouterSampleCRUDFilterStatsAndExport(t *testing.T) {
	db := openTestDB(t)
	clock := &fakeClock{t: time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)}
	db.SetClock(clock)

	u, err := db.CreateUser("router-owner", "Router Owner")
	if err != nil {
		t.Fatal(err)
	}
	b1, err := db.CreateBot(u.ID, "bot-1", "ilink", "p1", nil)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot(u.ID, "bot-2", "ilink", "p2", nil)
	if err != nil {
		t.Fatal(err)
	}

	// Record sample with minimal fields -> defaults applied
	s1 := &store.RouterSample{
		BotID:              b1.ID,
		CustomerID:         "cust-1",
		SenderID:           "wx-user-1",
		UserInput:          "今天北京天气怎么样",
		AvailableSkillsJSON: `[{"slug":"weather","name":"天气查询"}]`,
		PredictedAction:    "invoke_skill",
		PredictedSkillSlug: "weather",
		PredictedQuery:     "北京",
		PredictedJSON:      `{"action":"invoke_skill","skill_slug":"weather","query":"北京"}`,
		Confidence:         0.94,
		ModelName:          "qwen2.5:1.5b",
		LatencyMs:          180,
		ExecutionStatus:    "ok",
	}
	id1, err := db.RecordRouterSample(s1)
	if err != nil || id1 <= 0 {
		t.Fatalf("RecordRouterSample s1 failed: id=%d err=%v", id1, err)
	}
	got1, err := db.GetRouterSample(id1)
	if err != nil {
		t.Fatalf("GetRouterSample failed: %v", err)
	}
	if got1.RouteSource != store.RouterSourceAI || got1.LabelStatus != store.RouterLabelUnreviewed ||
		got1.ContextJSON != "[]" || got1.UserInput != s1.UserInput || got1.PredictedSkillSlug != "weather" ||
		got1.Confidence != 0.94 || got1.LatencyMs != 180 {
		t.Fatalf("unexpected s1: %+v", got1)
	}

	// Record additional samples covering all label/source/execution combinations
	clock.Advance(time.Minute)
	id2, err := db.RecordRouterSample(&store.RouterSample{
		BotID:              b1.ID,
		RouteSource:        store.RouterSourceAI,
		UserInput:          "帮我查下上海天气",
		PredictedAction:    "ai_chat",
		PredictedJSON:      `{"action":"ai_chat"}`,
		ExecutionStatus:    "error",
		LabelStatus:        store.RouterLabelCorrected,
		CorrectedJSON:      `{"action":"invoke_skill","skill_slug":"weather","query":"上海"}`,
	})
	if err != nil {
		t.Fatal(err)
	}

	clock.Advance(time.Minute)
	id3, err := db.RecordRouterSample(&store.RouterSample{
		BotID:           b1.ID,
		RouteSource:     store.RouterSourceFastPath,
		UserInput:       "天气 深圳",
		PredictedAction: "invoke_skill",
		PredictedSkillSlug: "weather",
		PredictedQuery:  "深圳",
		PredictedJSON:   `{"action":"invoke_skill","skill_slug":"weather","query":"深圳"}`,
		ExecutionStatus: "ok",
		LabelStatus:     store.RouterLabelVerified,
	})
	if err != nil {
		t.Fatal(err)
	}

	clock.Advance(time.Minute)
	id4, err := db.RecordRouterSample(&store.RouterSample{
		BotID:           b1.ID,
		RouteSource:     store.RouterSourceAI,
		UserInput:       "垃圾广告消息",
		PredictedAction: "ai_chat",
		PredictedJSON:   `{"action":"ai_chat"}`,
		ExecutionStatus: "ok", // ok execution, but rejected label must still be excluded!
		LabelStatus:     store.RouterLabelRejected,
	})
	if err != nil {
		t.Fatal(err)
	}

	clock.Advance(time.Minute)
	id5, err := db.RecordRouterSample(&store.RouterSample{
		BotID:           b1.ID,
		RouteSource:     store.RouterSourceAI,
		UserInput:       "超时失败的消息",
		PredictedAction: "ai_chat",
		PredictedJSON:   `{"action":"ai_chat"}`,
		ExecutionStatus: "error",
		LabelStatus:     store.RouterLabelUnreviewed,
	})
	if err != nil {
		t.Fatal(err)
	}

	clock.Advance(time.Minute)
	id6, err := db.RecordRouterSample(&store.RouterSample{
		BotID:           b2.ID,
		RouteSource:     store.RouterSourceAI,
		UserInput:       "bot2 的消息",
		PredictedAction: "menu",
		PredictedJSON:   `{"action":"menu"}`,
		ExecutionStatus: "ok",
		LabelStatus:     store.RouterLabelVerified,
	})
	if err != nil {
		t.Fatal(err)
	}

	// ListRouterSamples filtering & pagination
	list, total, err := db.ListRouterSamples(store.RouterSampleFilter{
		BotID: b1.ID,
		Limit: 2,
	})
	if err != nil || total != 5 || len(list) != 2 {
		t.Fatalf("ListRouterSamples bot1 page1: len=%d total=%d err=%v", len(list), total, err)
	}
	if list[0].ID != id5 || list[1].ID != id4 {
		t.Fatalf("expected newest first (id5, id4), got (%d, %d)", list[0].ID, list[1].ID)
	}

	// Filter by RouteSource + LabelStatus + ExecutionStatus
	fastList, fastTotal, err := db.ListRouterSamples(store.RouterSampleFilter{
		BotID:           b1.ID,
		RouteSource:     store.RouterSourceFastPath,
		LabelStatus:     store.RouterLabelVerified,
		ExecutionStatus: "ok",
	})
	if err != nil || fastTotal != 1 || len(fastList) != 1 || fastList[0].ID != id3 {
		t.Fatalf("fast path filter mismatch: len=%d total=%d err=%v", len(fastList), fastTotal, err)
	}

	// Filter by BotIDs
	scopedList, scopedTotal, err := db.ListRouterSamples(store.RouterSampleFilter{
		BotIDs: []string{b2.ID},
	})
	if err != nil || scopedTotal != 1 || len(scopedList) != 1 || scopedList[0].ID != id6 {
		t.Fatalf("BotIDs filter mismatch: len=%d total=%d err=%v", len(scopedList), scopedTotal, err)
	}

	// Stats per bot & global
	statsB1, err := db.GetRouterSampleStats(b1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if statsB1.Total != 5 || statsB1.Verified != 1 || statsB1.Corrected != 1 || statsB1.Unreviewed != 2 || statsB1.Rejected != 1 {
		t.Fatalf("unexpected bot1 stats: %+v", statsB1)
	}
	statsAll, err := db.GetRouterSampleStats("")
	if err != nil {
		t.Fatal(err)
	}
	if statsAll.Total != 6 || statsAll.Verified != 2 || statsAll.Corrected != 1 || statsAll.Unreviewed != 2 || statsAll.Rejected != 1 {
		t.Fatalf("unexpected global stats: %+v", statsAll)
	}

	// Export filtering: onlyGood=true, includeFastPath=true (bot1)
	// Expected: id3 (verified+fast_path), id2 (corrected+error), id1 (unreviewed+ok)
	// Excluded: id4 (rejected+ok), id5 (unreviewed+error), id6 (bot2)
	exp1, err := db.ListExportableRouterSamples(b1.ID, true, true, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(exp1) != 3 || exp1[0].ID != id3 || exp1[1].ID != id2 || exp1[2].ID != id1 {
		t.Fatalf("unexpected export(onlyGood=true, includeFastPath=true): %+v", exp1)
	}

	// Export filtering: onlyGood=true, includeFastPath=false (bot1)
	// Expected: id2, id1 (fast_path id3 excluded)
	exp2, err := db.ListExportableRouterSamples(b1.ID, true, false, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(exp2) != 2 || exp2[0].ID != id2 || exp2[1].ID != id1 {
		t.Fatalf("unexpected export(onlyGood=true, includeFastPath=false): %+v", exp2)
	}

	// Export filtering: onlyGood=false, includeFastPath=true (bot1)
	// Expected: id5, id3, id2, id1 (rejected id4 still excluded!)
	exp3, err := db.ListExportableRouterSamples(b1.ID, false, true, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(exp3) != 4 || exp3[0].ID != id5 || exp3[1].ID != id3 || exp3[2].ID != id2 || exp3[3].ID != id1 {
		t.Fatalf("unexpected export(onlyGood=false, includeFastPath=true): %+v", exp3)
	}

	// UpdateRouterSampleLabel
	if err := db.UpdateRouterSampleLabel(id1, store.RouterLabelVerified, ""); err != nil {
		t.Fatalf("UpdateRouterSampleLabel failed: %v", err)
	}
	got1After, err := db.GetRouterSample(id1)
	if err != nil || got1After.LabelStatus != store.RouterLabelVerified {
		t.Fatalf("expected verified label, got %+v err=%v", got1After, err)
	}
	if err := db.UpdateRouterSampleLabel(999999, store.RouterLabelVerified, ""); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing sample update, got %v", err)
	}

	// DeleteRouterSample
	if err := db.DeleteRouterSample(id5); err != nil {
		t.Fatalf("DeleteRouterSample failed: %v", err)
	}
	if _, err := db.GetRouterSample(id5); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows after delete, got %v", err)
	}
	if err := db.DeleteRouterSample(999999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing sample delete, got %v", err)
	}

	// Deleting bot cascades to router_samples
	if err := db.DeleteBot(b2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetRouterSample(id6); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected cascade delete of bot2 samples, got err=%v", err)
	}
}
