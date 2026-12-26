package skill

import (
	"strings"
	"testing"
	"time"
)

func TestRenderMenu_VisibilityGroupingAndBadges(t *testing.T) {
	skills := []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "1",
				Slug:        "owner-panel",
				Name:        "服务器状态",
				Category:    "运维工具",
				AccessLevel: AccessOwner,
				ShowInMenu:  true,
				Enabled:     true,
				SortOrder:   1,
				Triggers:    []TriggerRule{{Type: TriggerSlash, Value: "/status"}},
			},
		},
		{
			Skill: Skill{
				ID:             "2",
				Slug:           "drama",
				Name:           "短剧搜索",
				Category:       "", // defaults to "常用功能"
				AccessLevel:    AccessAll,
				DailyFreeLimit: 3,
				UsageHint:      "发送：短剧 剧名（如：短剧 斗破）",
				ShowInMenu:     true,
				Enabled:        true,
				SortOrder:      10,
				Triggers:       []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
			},
		},
		{
			Skill: Skill{
				ID:          "3",
				Slug:        "vip-export",
				Name:        "高清无水印",
				Category:    "VIP专区",
				AccessLevel: AccessVIP,
				ShowInMenu:  true,
				Enabled:     true,
				SortOrder:   20,
				Triggers:    []TriggerRule{{Type: TriggerPrefix, Value: "去水印"}},
			},
		},
		{
			Skill: Skill{
				ID:          "4",
				Slug:        "hidden",
				Name:        "隐藏功能",
				AccessLevel: AccessAll,
				ShowInMenu:  false,
				Enabled:     true,
				SortOrder:   5,
			},
		},
		{
			Skill: Skill{
				ID:          "5",
				Slug:        "disabled",
				Name:        "已禁用功能",
				AccessLevel: AccessAll,
				ShowInMenu:  true,
				Enabled:     false,
				SortOrder:   5,
			},
		},
	}

	bot := BotConfig{
		BotID:      "bot-1",
		MenuHeader: "欢迎使用智能助手",
	}

	// Normal user view: owner skill, hidden skill, disabled skill must NOT appear.
	userMenu := RenderMenu(bot, skills, false)
	if !strings.Contains(userMenu, "欢迎使用智能助手") {
		t.Errorf("missing custom header in menu:\n%s", userMenu)
	}
	if strings.Contains(userMenu, "服务器状态") || strings.Contains(userMenu, "/status") || strings.Contains(userMenu, "运维工具") {
		t.Errorf("owner skill leaked into normal user menu:\n%s", userMenu)
	}
	if strings.Contains(userMenu, "隐藏功能") || strings.Contains(userMenu, "已禁用功能") {
		t.Errorf("hidden/disabled skill appeared in menu:\n%s", userMenu)
	}
	if !strings.Contains(userMenu, "【常用功能】") {
		t.Errorf("expected default category 常用功能:\n%s", userMenu)
	}
	if !strings.Contains(userMenu, "短剧搜索 免费3次/天") {
		t.Errorf("expected free daily limit badge:\n%s", userMenu)
	}
	if !strings.Contains(userMenu, "发送：短剧 剧名（如：短剧 斗破）") {
		t.Errorf("expected usage hint in menu:\n%s", userMenu)
	}
	if !strings.Contains(userMenu, "高清无水印 [VIP]") {
		t.Errorf("expected VIP badge in menu:\n%s", userMenu)
	}
	if !strings.Contains(userMenu, "发送：去水印 <内容>") {
		t.Errorf("expected formatted prefix trigger example:\n%s", userMenu)
	}
	if !strings.Contains(userMenu, DefaultMenuFooter) {
		t.Errorf("expected default footer in menu:\n%s", userMenu)
	}

	// Owner view: owner skill SHOULD appear with badge and sorted first.
	ownerMenu := RenderMenu(bot, skills, true)
	if !strings.Contains(ownerMenu, "【运维工具】") || !strings.Contains(ownerMenu, "服务器状态 [仅本人]") {
		t.Errorf("expected owner skill in owner menu:\n%s", ownerMenu)
	}
	if strings.Index(ownerMenu, "【运维工具】") > strings.Index(ownerMenu, "【常用功能】") {
		t.Errorf("expected lower sort_order category first:\n%s", ownerMenu)
	}
}

func TestRenderAccountStatusAndRedeemResult(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, loc)

	freeCust := &Customer{ID: "c1", Plan: PlanFree, Points: 25}
	freeText := RenderAccountStatus(freeCust, false, now.Unix(), loc, []SkillQuotaSummary{
		{SkillName: "短剧搜索", DailyFreeLimit: 3, UsedToday: 1},
	})
	if !strings.Contains(freeText, "普通用户") || !strings.Contains(freeText, "25 积分") || !strings.Contains(freeText, "剩余 2/3 次") {
		t.Errorf("unexpected free account status:\n%s", freeText)
	}

	vipExp := now.Add(30 * 24 * time.Hour).Unix()
	vipCust := &Customer{ID: "c2", Plan: PlanVIP, VIPExpiresAt: vipExp, Points: 100}
	vipText := RenderAccountStatus(vipCust, false, now.Unix(), loc, nil)
	if !strings.Contains(vipText, "VIP 会员") || !strings.Contains(vipText, "2026-12-23") {
		t.Errorf("unexpected vip account status:\n%s", vipText)
	}

	redeemVIP := RenderRedeemResult(&RedemptionResult{
		Code:         "VIP30",
		Type:         CodeTypeVIPDays,
		Value:        30,
		NewPlan:      PlanVIP,
		VIPExpiresAt: vipExp,
	}, loc)
	if !strings.Contains(redeemVIP, "30 天") || !strings.Contains(redeemVIP, "2026-12-23") {
		t.Errorf("unexpected redeem VIP text: %s", redeemVIP)
	}

	redeemPts := RenderRedeemResult(&RedemptionResult{
		Code:      "PTS50",
		Type:      CodeTypePoints,
		Value:     50,
		NewPoints: 75,
	}, loc)
	if !strings.Contains(redeemPts, "50 积分") || !strings.Contains(redeemPts, "75") {
		t.Errorf("unexpected redeem points text: %s", redeemPts)
	}
}
