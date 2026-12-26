package skill

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	DefaultMenuCategory = "常用功能"
	DefaultMenuHeader   = "📋 功能菜单"
	DefaultMenuFooter   = "💡 发送「我的」查看会员/额度，发送「兑换 卡密」开通会员"
)

// SkillQuotaSummary holds one skill's daily free quota summary for account status display.
type SkillQuotaSummary struct {
	SkillName      string
	DailyFreeLimit int
	UsedToday      int
}

type menuGroup struct {
	Category     string
	MinSortOrder int
	Skills       []EffectiveSkill
}

// RenderMenu generates a dynamic WeChat-friendly menu from the bot's effective skills.
func RenderMenu(bot BotConfig, skills []EffectiveSkill, isOwner bool) string {
	var visible []EffectiveSkill
	for _, s := range skills {
		if !s.Enabled || !s.ShowInMenu {
			continue
		}
		if s.AccessLevel == AccessOwner && !isOwner {
			continue
		}
		visible = append(visible, s)
	}

	header := strings.TrimSpace(bot.MenuHeader)
	if header == "" {
		header = DefaultMenuHeader
	}
	footer := strings.TrimSpace(bot.MenuFooter)
	if footer == "" {
		footer = DefaultMenuFooter
	}

	var b strings.Builder
	b.WriteString(header)

	if len(visible) == 0 {
		b.WriteString("\n\n暂无可用功能。")
		b.WriteString("\n\n")
		b.WriteString(footer)
		return b.String()
	}

	// Group skills by category.
	groupMap := make(map[string]*menuGroup)
	for _, s := range visible {
		cat := strings.TrimSpace(s.Category)
		if cat == "" {
			cat = DefaultMenuCategory
		}
		g, ok := groupMap[cat]
		if !ok {
			g = &menuGroup{
				Category:     cat,
				MinSortOrder: s.SortOrder,
			}
			groupMap[cat] = g
		}
		if s.SortOrder < g.MinSortOrder {
			g.MinSortOrder = s.SortOrder
		}
		g.Skills = append(g.Skills, s)
	}

	groups := make([]*menuGroup, 0, len(groupMap))
	for _, g := range groupMap {
		sort.Slice(g.Skills, func(i, j int) bool {
			if g.Skills[i].SortOrder != g.Skills[j].SortOrder {
				return g.Skills[i].SortOrder < g.Skills[j].SortOrder
			}
			if g.Skills[i].Name != g.Skills[j].Name {
				return g.Skills[i].Name < g.Skills[j].Name
			}
			return g.Skills[i].Slug < g.Skills[j].Slug
		})
		groups = append(groups, g)
	}

	sort.Slice(groups, func(i, j int) bool {
		if groups[i].MinSortOrder != groups[j].MinSortOrder {
			return groups[i].MinSortOrder < groups[j].MinSortOrder
		}
		return groups[i].Category < groups[j].Category
	})

	for _, g := range groups {
		b.WriteString("\n\n【")
		b.WriteString(g.Category)
		b.WriteString("】")
		for _, s := range g.Skills {
			b.WriteString("\n• ")
			name := strings.TrimSpace(s.Name)
			if name == "" {
				name = s.Slug
			}
			b.WriteString(name)

			if badge := formatSkillBadge(s); badge != "" {
				b.WriteString(" ")
				b.WriteString(badge)
			}

			if example := formatTriggerExample(s); example != "" {
				b.WriteString("\n  ")
				b.WriteString(example)
			} else if desc := strings.TrimSpace(s.Description); desc != "" {
				b.WriteString("\n  ")
				b.WriteString(desc)
			}
		}
	}

	b.WriteString("\n\n")
	b.WriteString(footer)
	return b.String()
}

func formatSkillBadge(s EffectiveSkill) string {
	switch s.AccessLevel {
	case AccessOwner:
		return "[仅本人]"
	case AccessVIP:
		if s.CostPoints > 0 {
			return fmt.Sprintf("[VIP / %d积分]", s.CostPoints)
		}
		return "[VIP]"
	default: // AccessAll or unset
		if s.DailyFreeLimit > 0 {
			return fmt.Sprintf("免费%d次/天", s.DailyFreeLimit)
		}
		return ""
	}
}

func formatTriggerExample(s EffectiveSkill) string {
	if hint := strings.TrimSpace(s.UsageHint); hint != "" {
		return hint
	}
	for _, rule := range s.Triggers {
		val := strings.TrimSpace(rule.Value)
		if val == "" {
			continue
		}
		switch rule.Type {
		case TriggerSlash:
			return "发送：" + normalizeSlashTrigger(val)
		case TriggerExact:
			return "发送：" + val
		case TriggerPrefix:
			return "发送：" + val + " <内容>"
		case TriggerRegex:
			if desc := strings.TrimSpace(s.Description); desc != "" {
				return desc
			}
			return ""
		}
	}
	return ""
}

// RenderAccountStatus renders the customer self-service account overview ("我的").
func RenderAccountStatus(customer *Customer, isOwner bool, nowUnix int64, loc *time.Location, quotas []SkillQuotaSummary) string {
	if loc == nil {
		loc = time.Local
	}
	var b strings.Builder
	b.WriteString("👤 我的账户\n")

	if isOwner {
		b.WriteString("身份：管理员（无限制）\n")
	} else if customer.IsVIP(nowUnix) {
		if customer.VIPExpiresAt == 0 {
			b.WriteString("会员状态：VIP 会员（永久有效）\n")
		} else {
			exp := time.Unix(customer.VIPExpiresAt, 0).In(loc).Format("2006-01-02 15:04")
			b.WriteString(fmt.Sprintf("会员状态：VIP 会员（有效期至 %s）\n", exp))
		}
	} else {
		b.WriteString("会员状态：普通用户\n")
	}

	points := 0
	if customer != nil {
		points = customer.Points
	}
	b.WriteString(fmt.Sprintf("积分余额：%d 积分", points))

	if !isOwner && !customer.IsVIP(nowUnix) && len(quotas) > 0 {
		b.WriteString("\n\n📊 今日免费额度：")
		for _, q := range quotas {
			remaining := q.DailyFreeLimit - q.UsedToday
			if remaining < 0 {
				remaining = 0
			}
			b.WriteString(fmt.Sprintf("\n• %s：剩余 %d/%d 次", q.SkillName, remaining, q.DailyFreeLimit))
		}
	}

	b.WriteString("\n\n💡 发送「兑换 卡密」开通会员或充值积分，发送「菜单」查看全部功能")
	return b.String()
}

// RenderRedeemResult formats a successful redemption result into a WeChat reply.
func RenderRedeemResult(res *RedemptionResult, loc *time.Location) string {
	if res == nil {
		return "✅ 兑换成功！"
	}
	if loc == nil {
		loc = time.Local
	}
	switch res.Type {
	case CodeTypeVIPDays:
		if res.VIPExpiresAt == 0 {
			return fmt.Sprintf("🎉 兑换成功！已开通永久 VIP 会员（+%d 天）。", res.Value)
		}
		exp := time.Unix(res.VIPExpiresAt, 0).In(loc).Format("2006-01-02 15:04")
		return fmt.Sprintf("🎉 兑换成功！VIP 会员已增加 %d 天，当前有效期至 %s。", res.Value, exp)
	case CodeTypePoints:
		return fmt.Sprintf("🎉 兑换成功！已到账 %d 积分，当前积分余额：%d。", res.Value, res.NewPoints)
	default:
		return "🎉 兑换成功！"
	}
}
