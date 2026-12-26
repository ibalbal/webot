package skill

import (
	"testing"
)

func TestRouter_MatchSystemCommand(t *testing.T) {
	r := NewRouter()

	tests := []struct {
		input    string
		wantOK   bool
		wantType SystemCommandType
		wantArg  string
	}{
		// Menu variants
		{"菜单", true, SystemCmdMenu, ""},
		{"  功能  ", true, SystemCmdMenu, ""},
		{"帮助", true, SystemCmdMenu, ""},
		{"menu", true, SystemCmdMenu, ""},
		{"MENU", true, SystemCmdMenu, ""},
		{"help", true, SystemCmdMenu, ""},
		{"/menu", true, SystemCmdMenu, ""},
		{"/HELP", true, SystemCmdMenu, ""},

		// Account variants
		{"我的", true, SystemCmdAccount, ""},
		{"账户", true, SystemCmdAccount, ""},
		{"会员", true, SystemCmdAccount, ""},
		{"余额", true, SystemCmdAccount, ""},
		{"my", true, SystemCmdAccount, ""},
		{"/MY", true, SystemCmdAccount, ""},

		// Redeem variants
		{"兑换 VIP2026", true, SystemCmdRedeem, "VIP2026"},
		{"兑换   VIP-2026  ", true, SystemCmdRedeem, "VIP-2026"},
		{"兑换:ABC123", true, SystemCmdRedeem, "ABC123"},
		{"兑换：ABC123", true, SystemCmdRedeem, "ABC123"},
		{"兑换：  ABC123", true, SystemCmdRedeem, "ABC123"},
		{"卡密 CODE99", true, SystemCmdRedeem, "CODE99"},
		{"卡密:CODE99", true, SystemCmdRedeem, "CODE99"},
		{"redeem XYZ", true, SystemCmdRedeem, "XYZ"},
		{"REDEEM:XYZ", true, SystemCmdRedeem, "XYZ"},
		{"/redeem XYZ", true, SystemCmdRedeem, "XYZ"},
		{"兑换", true, SystemCmdRedeem, ""},
		{"/redeem", true, SystemCmdRedeem, ""},

		// Non-matches
		{"", false, SystemCmdNone, ""},
		{"   ", false, SystemCmdNone, ""},
		{"菜单推荐", false, SystemCmdNone, ""},
		{"redeemable", false, SystemCmdNone, ""},
		{"兑换说明", false, SystemCmdNone, ""},
		{"短剧 斗破", false, SystemCmdNone, ""},
	}

	for _, tc := range tests {
		got, ok := r.MatchSystemCommand(tc.input)
		if ok != tc.wantOK || got.Type != tc.wantType || got.Arg != tc.wantArg {
			t.Errorf("MatchSystemCommand(%q) = (%+v, %v), want ({Type:%q Arg:%q}, %v)",
				tc.input, got, ok, tc.wantType, tc.wantArg, tc.wantOK)
		}
	}
}

func TestRouter_PrefixParsing(t *testing.T) {
	r := NewRouter()
	skills := []EffectiveSkill{
		{
			Skill: Skill{
				ID:        "s1",
				Slug:      "drama",
				Name:      "短剧搜索",
				Type:      SkillTypeHTTP,
				Enabled:   true,
				SortOrder: 10,
				Triggers:  []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
			},
		},
		{
			Skill: Skill{
				ID:        "s2",
				Slug:      "drama-rank",
				Name:      "短剧排行",
				Type:      SkillTypeHTTP,
				Enabled:   true,
				SortOrder: 20, // Higher sort order, but longer prefix must win!
				Triggers:  []TriggerRule{{Type: TriggerPrefix, Value: "短剧排行"}},
			},
		},
		{
			Skill: Skill{
				ID:        "s3",
				Slug:      "ai",
				Name:      "AI助手",
				Type:      SkillTypeBuiltin,
				Enabled:   true,
				SortOrder: 5,
				Triggers:  []TriggerRule{{Type: TriggerPrefix, Value: "ai"}},
			},
		},
	}

	tests := []struct {
		input     string
		wantOK    bool
		wantSlug  string
		wantQuery string
	}{
		{"短剧 斗破", true, "drama", "斗破"},
		{"短剧:斗破", true, "drama", "斗破"},
		{"短剧：斗破", true, "drama", "斗破"},
		{"短剧： 斗破苍穹", true, "drama", "斗破苍穹"},
		{"短剧:a:b", true, "drama", "a:b"},
		{"短剧斗破", true, "drama", "斗破"},
		{"短剧", true, "drama", ""},
		{"短剧：", true, "drama", ""},
		{"短剧排行 热门", true, "drama-rank", "热门"},
		{"短剧排行", true, "drama-rank", ""},
		{"ai 你好", true, "ai", "你好"},
		{"AI:hello world", true, "ai", "hello world"},
		{"ai写诗", true, "ai", "写诗"},
		{"airplane", false, "", ""}, // ASCII word boundary protection
	}

	for _, tc := range tests {
		m, ok := r.MatchSkill(tc.input, skills)
		if ok != tc.wantOK {
			t.Errorf("MatchSkill(%q) matched=%v, want %v", tc.input, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if m.Skill.Slug != tc.wantSlug || m.Query != tc.wantQuery || m.TriggerType != TriggerPrefix {
			t.Errorf("MatchSkill(%q) = {slug:%q query:%q type:%q}, want {slug:%q query:%q type:%q}",
				tc.input, m.Skill.Slug, m.Query, m.TriggerType, tc.wantSlug, tc.wantQuery, TriggerPrefix)
		}
	}
}

func TestRouter_PriorityOrder(t *testing.T) {
	r := NewRouter()
	skills := []EffectiveSkill{
		{
			Skill: Skill{
				ID: "regex", Slug: "regex-skill", Enabled: true, SortOrder: 1,
				Triggers: []TriggerRule{{Type: TriggerRegex, Value: `^/cmd.*`}},
			},
		},
		{
			Skill: Skill{
				ID: "prefix", Slug: "prefix-skill", Enabled: true, SortOrder: 2,
				Triggers: []TriggerRule{
					{Type: TriggerPrefix, Value: "/cmd"},
					{Type: TriggerPrefix, Value: "ping"},
				},
			},
		},
		{
			Skill: Skill{
				ID: "exact", Slug: "exact-skill", Enabled: true, SortOrder: 3,
				Triggers: []TriggerRule{{Type: TriggerExact, Value: "ping"}},
			},
		},
		{
			Skill: Skill{
				ID: "slash", Slug: "slash-skill", Enabled: true, SortOrder: 4,
				Triggers: []TriggerRule{{Type: TriggerSlash, Value: "/cmd"}},
			},
		},
		{
			Skill: Skill{
				ID: "disabled", Slug: "disabled-skill", Enabled: false, SortOrder: 0,
				Triggers: []TriggerRule{{Type: TriggerExact, Value: "ping"}},
			},
		},
	}

	// slash beats prefix & regex even with higher SortOrder
	m, ok := r.MatchSkill("/cmd hello world", skills)
	if !ok || m.Skill.Slug != "slash-skill" || m.Query != "hello world" {
		t.Fatalf("slash priority failed: got (%+v, %v)", m, ok)
	}

	// exact beats prefix (and disabled skill is ignored)
	m, ok = r.MatchSkill("ping", skills)
	if !ok || m.Skill.Slug != "exact-skill" || m.TriggerType != TriggerExact {
		t.Fatalf("exact priority failed: got (%+v, %v)", m, ok)
	}

	// prefix matches when exact doesn't
	m, ok = r.MatchSkill("ping 127.0.0.1", skills)
	if !ok || m.Skill.Slug != "prefix-skill" || m.Query != "127.0.0.1" {
		t.Fatalf("prefix match failed: got (%+v, %v)", m, ok)
	}

	// regex matches when slash/exact/prefix don't
	skillsRegexOnly := []EffectiveSkill{
		{
			Skill: Skill{
				ID: "bad-re", Slug: "bad-re", Enabled: true, SortOrder: 1,
				Triggers: []TriggerRule{{Type: TriggerRegex, Value: "[invalid("}},
			},
		},
		{
			Skill: Skill{
				ID: "order-re", Slug: "order-lookup", Enabled: true, SortOrder: 2,
				Triggers: []TriggerRule{{Type: TriggerRegex, Value: `^ORD-\d{4}$`}},
			},
		},
	}
	m, ok = r.MatchSkill("ORD-1234", skillsRegexOnly)
	if !ok || m.Skill.Slug != "order-lookup" || m.Query != "ORD-1234" {
		t.Fatalf("regex match failed: got (%+v, %v)", m, ok)
	}
}

func TestValidateTriggerRule(t *testing.T) {
	if err := ValidateTriggerRule(TriggerRule{Type: TriggerPrefix, Value: "短剧"}); err != nil {
		t.Fatalf("expected valid prefix rule, got %v", err)
	}
	if err := ValidateTriggerRule(TriggerRule{Type: TriggerRegex, Value: `^abc\d+$`}); err != nil {
		t.Fatalf("expected valid regex rule, got %v", err)
	}
	if err := ValidateTriggerRule(TriggerRule{Type: TriggerRegex, Value: `[unclosed`}); err == nil {
		t.Fatal("expected error for invalid regex")
	}
	if err := ValidateTriggerRule(TriggerRule{Type: "unknown", Value: "x"}); err == nil {
		t.Fatal("expected error for unsupported trigger type")
	}
	if err := ValidateTriggerRule(TriggerRule{Type: TriggerExact, Value: "   "}); err == nil {
		t.Fatal("expected error for empty value")
	}
}
