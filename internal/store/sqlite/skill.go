package sqlite

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/store"
)

// A NULL owner on a legacy custom skill means it could not be attributed.
// It must never make that skill visible to other users.
const visibleSkill = `(owner_id = ? OR (owner_id IS NULL AND skill_type = 'builtin' AND id IN ('builtin-ai-chat','builtin-ai-control')))`

const skillSelectCols = `id, slug, name, category, description, usage_hint, triggers_json,
	skill_type, config_json, access_level, daily_free_limit, vip_daily_limit, cost_points,
	deny_reply, require_query, sort_order, enabled, show_in_menu, created_at, updated_at`

func scanSkill(scanner interface{ Scan(...any) error }) (*store.Skill, error) {
	sk := &store.Skill{}
	var triggersStr, configStr string
	var requireQuery, enabled, showInMenu int
	err := scanner.Scan(
		&sk.ID, &sk.Slug, &sk.Name, &sk.Category, &sk.Description, &sk.UsageHint, &triggersStr,
		&sk.SkillType, &configStr, &sk.AccessLevel, &sk.DailyFreeLimit, &sk.VIPDailyLimit, &sk.CostPoints,
		&sk.DenyReply, &requireQuery, &sk.SortOrder, &enabled, &showInMenu, &sk.CreatedAt, &sk.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if triggersStr != "" {
		_ = json.Unmarshal([]byte(triggersStr), &sk.Triggers)
	}
	if sk.Triggers == nil {
		sk.Triggers = []string{}
	}
	if configStr == "" {
		configStr = "{}"
	}
	sk.Config = json.RawMessage(configStr)
	sk.RequireQuery = requireQuery != 0
	sk.Enabled = enabled != 0
	sk.ShowInMenu = showInMenu != 0
	return sk, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (db *DB) CreateSkill(userID string, sk *store.Skill) (*store.Skill, error) {
	if userID == "" || sk.SkillType == "builtin" || sk.Slug == "ai-control" || sk.Slug == "ai-chat" {
		return nil, fmt.Errorf("invalid custom skill or owner")
	}
	if sk.ID == "" {
		sk.ID = uuid.New().String()
	}
	if sk.SkillType == "" {
		sk.SkillType = "http"
	}
	if sk.AccessLevel == "" {
		sk.AccessLevel = "all"
	}
	if sk.Triggers == nil {
		sk.Triggers = []string{}
	}
	triggersBytes, err := json.Marshal(sk.Triggers)
	if err != nil {
		return nil, err
	}
	cfgStr := "{}"
	if len(sk.Config) > 0 {
		cfgStr = string(sk.Config)
	}
	now := db.now()
	_, err = db.Exec(`INSERT INTO skills (
		id, slug, name, category, description, usage_hint, triggers_json,
		skill_type, config_json, access_level, daily_free_limit, vip_daily_limit, cost_points,
		deny_reply, require_query, sort_order, enabled, show_in_menu, created_at, updated_at, owner_id
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sk.ID, sk.Slug, sk.Name, sk.Category, sk.Description, sk.UsageHint, string(triggersBytes),
		sk.SkillType, cfgStr, sk.AccessLevel, sk.DailyFreeLimit, sk.VIPDailyLimit, sk.CostPoints,
		sk.DenyReply, boolToInt(sk.RequireQuery), sk.SortOrder, boolToInt(sk.Enabled), boolToInt(sk.ShowInMenu),
		now, now, userID,
	)
	if err != nil {
		return nil, err
	}
	cp := *sk
	cp.Config = json.RawMessage(cfgStr)
	cp.CreatedAt = now
	cp.UpdatedAt = now
	return &cp, nil
}

func (db *DB) GetSkill(userID, id string) (*store.Skill, error) {
	return scanSkill(db.QueryRow("SELECT "+skillSelectCols+" FROM skills WHERE id = ? AND "+visibleSkill, id, userID))
}

func (db *DB) GetSkillBySlug(userID, slug string) (*store.Skill, error) {
	return scanSkill(db.QueryRow("SELECT "+skillSelectCols+" FROM skills WHERE slug = ? AND "+visibleSkill, slug, userID))
}

func (db *DB) ListSkills(userID string) ([]store.Skill, error) {
	rows, err := db.Query("SELECT "+skillSelectCols+" FROM skills WHERE "+visibleSkill+" ORDER BY sort_order ASC, created_at ASC", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.Skill{}
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sk)
	}
	return out, rows.Err()
}

func (db *DB) UpdateSkill(userID string, sk *store.Skill) error {
	if sk.Triggers == nil {
		sk.Triggers = []string{}
	}
	triggersBytes, err := json.Marshal(sk.Triggers)
	if err != nil {
		return err
	}
	cfgStr := "{}"
	if len(sk.Config) > 0 {
		cfgStr = string(sk.Config)
	}
	res, err := db.Exec(`UPDATE skills SET
		slug = ?, name = ?, category = ?, description = ?, usage_hint = ?, triggers_json = ?,
		skill_type = ?, config_json = ?, access_level = ?, daily_free_limit = ?, vip_daily_limit = ?, cost_points = ?,
		deny_reply = ?, require_query = ?, sort_order = ?, enabled = ?, show_in_menu = ?, updated_at = ?
		WHERE id = ? AND (
			(owner_id = ? AND skill_type <> 'builtin' AND ? <> 'builtin' AND ? NOT IN ('ai-control','ai-chat'))
			OR (owner_id IS NULL AND skill_type = 'builtin' AND ? = 'builtin' AND slug = ?
				AND id IN ('builtin-ai-chat','builtin-ai-control')
				AND EXISTS (SELECT 1 FROM users WHERE id = ? AND status = 'active' AND role IN ('admin','superadmin')))
		)`,
		sk.Slug, sk.Name, sk.Category, sk.Description, sk.UsageHint, string(triggersBytes),
		sk.SkillType, cfgStr, sk.AccessLevel, sk.DailyFreeLimit, sk.VIPDailyLimit, sk.CostPoints,
		sk.DenyReply, boolToInt(sk.RequireQuery), sk.SortOrder, boolToInt(sk.Enabled), boolToInt(sk.ShowInMenu),
		db.now(), sk.ID, userID, sk.SkillType, sk.Slug, sk.SkillType, sk.Slug, userID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) DeleteSkill(userID, id string) error {
	res, err := db.Exec("DELETE FROM skills WHERE id = ? AND owner_id = ? AND skill_type <> 'builtin'", id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) SeedBuiltinSkills() error {
	builtins := []store.Skill{
		{
			ID:          "builtin-ai-control",
			Slug:        "ai-control",
			Name:        "远程电脑控制",
			Category:    "设备控制",
			Description: "通过自然语言远程查看、连接或操作已绑定的电脑（运行 Claude / Codex 读写代码与文件、发送附件）",
			UsageHint:   "直接说：查看我的电脑 / 帮我查下电脑项目报错",
			Triggers:    []string{},
			SkillType:   "builtin",
			Config:      json.RawMessage(`{}`),
			AccessLevel: "owner",
			SortOrder:   10,
			Enabled:     true,
			ShowInMenu:  true,
		},
		{
			ID:          "builtin-ai-chat",
			Slug:        "ai-chat",
			Name:        "AI 智能对话",
			Category:    "AI 助手",
			Description: "调用大模型进行智能问答、写作与对话",
			UsageHint:   "ai 你好",
			Triggers:    []string{"ai"},
			SkillType:   "builtin",
			Config:      json.RawMessage(`{}`),
			AccessLevel: "all",
			SortOrder:   20,
			Enabled:     true,
			ShowInMenu:  true,
		},
	}

	now := db.now()
	for _, sk := range builtins {
		triggersBytes, _ := json.Marshal(sk.Triggers)
		_, err := db.Exec(`INSERT INTO skills (
			id, slug, name, category, description, usage_hint, triggers_json,
			skill_type, config_json, access_level, daily_free_limit, vip_daily_limit, cost_points,
			deny_reply, require_query, sort_order, enabled, show_in_menu, created_at, updated_at
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT DO NOTHING`,
			sk.ID, sk.Slug, sk.Name, sk.Category, sk.Description, sk.UsageHint, string(triggersBytes),
			sk.SkillType, string(sk.Config), sk.AccessLevel, sk.DailyFreeLimit, sk.VIPDailyLimit, sk.CostPoints,
			sk.DenyReply, boolToInt(sk.RequireQuery), sk.SortOrder, boolToInt(sk.Enabled), boolToInt(sk.ShowInMenu),
			now, now,
		)
		if err != nil {
			return err
		}
	}
	// Migrate previously seeded /webot slash trigger to natural-language AI routing.
	_, _ = db.Exec(`UPDATE skills SET triggers_json = '[]',
		description = '通过自然语言远程查看、连接或操作已绑定的电脑（运行 Claude / Codex 读写代码与文件、发送附件）',
		usage_hint = '直接说：查看我的电脑 / 帮我查下电脑项目报错',
		updated_at = ?
		WHERE id = 'builtin-ai-control' AND triggers_json = '["/webot"]'`, now)
	return nil
}

// --- BotSkills ---

func nullableBool(b *bool) any {
	if b == nil {
		return nil
	}
	return boolToInt(*b)
}

func nullableInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func (db *DB) UpsertBotSkill(bs *store.BotSkill) error {
	now := db.now()
	res, err := db.Exec(`INSERT INTO bot_skills (
		bot_id, skill_id, enabled, show_in_menu, sort_order, daily_free_limit, vip_daily_limit, cost_points, updated_at
	) SELECT ?,?,?,?,?,?,?,?,? WHERE EXISTS (
		SELECT 1 FROM skills s JOIN bots b ON b.id = ?
		WHERE s.id = ? AND (s.owner_id = b.user_id OR (s.owner_id IS NULL AND s.skill_type = 'builtin'
			AND s.id IN ('builtin-ai-chat','builtin-ai-control')))
	)
	ON CONFLICT(bot_id, skill_id) DO UPDATE SET
		enabled = excluded.enabled,
		show_in_menu = excluded.show_in_menu,
		sort_order = excluded.sort_order,
		daily_free_limit = excluded.daily_free_limit,
		vip_daily_limit = excluded.vip_daily_limit,
		cost_points = excluded.cost_points,
		updated_at = excluded.updated_at`,
		bs.BotID, bs.SkillID,
		nullableBool(bs.Enabled), nullableBool(bs.ShowInMenu), nullableInt(bs.SortOrder),
		nullableInt(bs.DailyFreeLimit), nullableInt(bs.VIPDailyLimit), nullableInt(bs.CostPoints),
		now, bs.BotID, bs.SkillID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) ListBotSkills(botID string) ([]store.BotSkill, error) {
	rows, err := db.Query(`SELECT bot_id, skill_id, enabled, show_in_menu, sort_order,
		daily_free_limit, vip_daily_limit, cost_points, updated_at
		FROM bot_skills WHERE bot_id = ?`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []store.BotSkill{}
	for rows.Next() {
		var bs store.BotSkill
		var enabled, showInMenu, sortOrder, freeLimit, vipLimit, costPoints sql.NullInt64
		if err := rows.Scan(&bs.BotID, &bs.SkillID, &enabled, &showInMenu, &sortOrder,
			&freeLimit, &vipLimit, &costPoints, &bs.UpdatedAt); err != nil {
			return nil, err
		}
		if enabled.Valid {
			v := enabled.Int64 != 0
			bs.Enabled = &v
		}
		if showInMenu.Valid {
			v := showInMenu.Int64 != 0
			bs.ShowInMenu = &v
		}
		if sortOrder.Valid {
			v := int(sortOrder.Int64)
			bs.SortOrder = &v
		}
		if freeLimit.Valid {
			v := int(freeLimit.Int64)
			bs.DailyFreeLimit = &v
		}
		if vipLimit.Valid {
			v := int(vipLimit.Int64)
			bs.VIPDailyLimit = &v
		}
		if costPoints.Valid {
			v := int(costPoints.Int64)
			bs.CostPoints = &v
		}
		out = append(out, bs)
	}
	return out, rows.Err()
}

func (db *DB) ListEffectiveBotSkills(botID string) ([]store.EffectiveBotSkill, error) {
	var userID string
	if err := db.QueryRow("SELECT user_id FROM bots WHERE id = ?", botID).Scan(&userID); err != nil {
		return nil, err
	}
	skills, err := db.ListSkills(userID)
	if err != nil {
		return nil, err
	}
	overrides, err := db.ListBotSkills(botID)
	if err != nil {
		return nil, err
	}
	bySkill := make(map[string]store.BotSkill, len(overrides))
	for _, ov := range overrides {
		bySkill[ov.SkillID] = ov
	}

	out := make([]store.EffectiveBotSkill, 0, len(skills))
	for _, sk := range skills {
		eff := store.EffectiveBotSkill{
			Skill: sk,
			BotID: botID,
		}
		if ov, ok := bySkill[sk.ID]; ok {
			eff.HasOverride = true
			if ov.Enabled != nil {
				eff.Enabled = sk.Enabled && *ov.Enabled
			}
			if ov.ShowInMenu != nil {
				eff.ShowInMenu = *ov.ShowInMenu
			}
			if ov.SortOrder != nil {
				eff.SortOrder = *ov.SortOrder
			}
			if ov.DailyFreeLimit != nil {
				eff.DailyFreeLimit = *ov.DailyFreeLimit
			}
			if ov.VIPDailyLimit != nil {
				eff.VIPDailyLimit = *ov.VIPDailyLimit
			}
			if ov.CostPoints != nil {
				eff.CostPoints = *ov.CostPoints
			}
		}
		out = append(out, eff)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out, nil
}

// --- Customers ---

const customerSelectCols = `id, bot_id, sender_id, remark, plan, vip_expires_at, points, blocked, first_seen_at, last_active_at`

func scanCustomer(scanner interface{ Scan(...any) error }) (*store.BotCustomer, error) {
	c := &store.BotCustomer{}
	var blocked int
	err := scanner.Scan(
		&c.ID, &c.BotID, &c.SenderID, &c.Remark, &c.Plan, &c.VIPExpiresAt,
		&c.Points, &blocked, &c.FirstSeenAt, &c.LastActiveAt,
	)
	if err != nil {
		return nil, err
	}
	c.Blocked = blocked != 0
	return c, nil
}

func (db *DB) UpsertCustomer(botID, senderID string) (*store.BotCustomer, error) {
	now := db.now()
	id := uuid.New().String()
	_, err := db.Exec(`INSERT INTO bot_customers (id, bot_id, sender_id, first_seen_at, last_active_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(bot_id, sender_id) DO UPDATE SET last_active_at = excluded.last_active_at`,
		id, botID, senderID, now, now,
	)
	if err != nil {
		return nil, err
	}
	return db.GetCustomerBySender(botID, senderID)
}

func (db *DB) GetCustomer(id string) (*store.BotCustomer, error) {
	return scanCustomer(db.QueryRow("SELECT "+customerSelectCols+" FROM bot_customers WHERE id = ?", id))
}

func (db *DB) GetCustomerBySender(botID, senderID string) (*store.BotCustomer, error) {
	return scanCustomer(db.QueryRow("SELECT "+customerSelectCols+" FROM bot_customers WHERE bot_id = ? AND sender_id = ?", botID, senderID))
}

func (db *DB) ListCustomers(userID, botID, query, plan string, limit, offset int) ([]store.BotCustomer, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := []string{"bot_id IN (SELECT id FROM bots WHERE user_id = ?)"}
	args := []any{userID}
	if botID != "" {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	if q := strings.TrimSpace(query); q != "" {
		where = append(where, "(sender_id LIKE ? OR remark LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like)
	}
	if plan != "" {
		where = append(where, "plan = ?")
		args = append(args, plan)
	}
	whereClause := " WHERE " + strings.Join(where, " AND ")

	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM bot_customers"+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := db.Query("SELECT "+customerSelectCols+" FROM bot_customers"+whereClause+" ORDER BY last_active_at DESC LIMIT ? OFFSET ?", listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []store.BotCustomer{}
	for rows.Next() {
		c, err := scanCustomer(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *c)
	}
	return out, total, rows.Err()
}

func (db *DB) UpdateCustomer(id string, patch store.CustomerPatch) error {
	sets := []string{}
	args := []any{}
	if patch.Remark != nil {
		sets = append(sets, "remark = ?")
		args = append(args, *patch.Remark)
	}
	if patch.Plan != nil {
		sets = append(sets, "plan = ?")
		args = append(args, *patch.Plan)
	}
	if patch.VIPExpiresAt != nil {
		sets = append(sets, "vip_expires_at = ?")
		args = append(args, *patch.VIPExpiresAt)
	}
	if patch.Points != nil {
		sets = append(sets, "points = ?")
		args = append(args, *patch.Points)
	} else if patch.PointsDelta != nil {
		sets = append(sets, "points = MAX(0, points + ?)")
		args = append(args, *patch.PointsDelta)
	}
	if patch.Blocked != nil {
		sets = append(sets, "blocked = ?")
		args = append(args, boolToInt(*patch.Blocked))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	res, err := db.Exec("UPDATE bot_customers SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) DeductCustomerPoints(customerID string, cost int) error {
	if cost <= 0 {
		return nil
	}
	res, err := db.Exec("UPDATE bot_customers SET points = points - ?, last_active_at = ? WHERE id = ? AND points >= ?",
		cost, db.now(), customerID, cost)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return store.ErrInsufficientPoints
	}
	return nil
}

func (db *DB) RefundCustomerPoints(customerID string, amount int) error {
	if amount <= 0 {
		return nil
	}
	res, err := db.Exec("UPDATE bot_customers SET points = points + ? WHERE id = ?", amount, customerID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- RedemptionCodes ---

func (db *DB) CreateRedemptionCodes(userID string, codes []store.RedemptionCode) ([]store.RedemptionCode, error) {
	if len(codes) == 0 {
		return []store.RedemptionCode{}, nil
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := db.now()
	created := make([]store.RedemptionCode, 0, len(codes))
	for _, rc := range codes {
		if rc.ID == "" {
			rc.ID = uuid.New().String()
		}
		rc.Code = strings.ToUpper(strings.TrimSpace(rc.Code))
		if rc.MaxUses <= 0 {
			rc.MaxUses = 1
		}
		rc.UsedCount = 0
		rc.CreatedAt = now
		res, err := tx.Exec(`INSERT INTO redemption_codes
			(id, bot_id, code, reward_type, reward_value, max_uses, used_count, expires_at, note, created_at, owner_id)
			SELECT ?,?,?,?,?,?,0,?,?,?,? WHERE ? = '' OR EXISTS (SELECT 1 FROM bots WHERE id = ? AND user_id = ?)`,
			rc.ID, rc.BotID, rc.Code, rc.RewardType, rc.RewardValue, rc.MaxUses, rc.ExpiresAt, rc.Note, rc.CreatedAt, userID, rc.BotID, rc.BotID, userID,
		)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, store.ErrCodeBotMismatch
		}
		created = append(created, rc)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return created, nil
}

func (db *DB) ListRedemptionCodes(userID, botID string, limit, offset int) ([]store.RedemptionCode, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := " WHERE owner_id = ?"
	args := []any{userID}
	if botID != "" {
		where += " AND (bot_id = ? OR bot_id = '')"
		args = append(args, botID)
	}

	var total int
	if err := db.QueryRow("SELECT COUNT(*) FROM redemption_codes"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := db.Query(`SELECT id, bot_id, code, reward_type, reward_value, max_uses, used_count, expires_at, note, created_at
		FROM redemption_codes`+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []store.RedemptionCode{}
	for rows.Next() {
		var rc store.RedemptionCode
		if err := rows.Scan(&rc.ID, &rc.BotID, &rc.Code, &rc.RewardType, &rc.RewardValue,
			&rc.MaxUses, &rc.UsedCount, &rc.ExpiresAt, &rc.Note, &rc.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, rc)
	}
	return out, total, rows.Err()
}

func (db *DB) DeleteRedemptionCode(userID, id string) error {
	res, err := db.Exec("DELETE FROM redemption_codes WHERE id = ? AND owner_id = ?", id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (db *DB) RedeemCode(botID, customerID, code string, nowUnix int64) (*store.RedemptionResult, error) {
	normalized := strings.ToUpper(strings.TrimSpace(code))
	if normalized == "" {
		return nil, store.ErrInvalidCode
	}
	if nowUnix <= 0 {
		nowUnix = db.now()
	}

	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var rc store.RedemptionCode
	err = tx.QueryRow(`SELECT id, bot_id, code, reward_type, reward_value, max_uses, used_count, expires_at
		FROM redemption_codes WHERE UPPER(code) = ? AND owner_id = (SELECT user_id FROM bots WHERE id = ?)`, normalized, botID).Scan(
		&rc.ID, &rc.BotID, &rc.Code, &rc.RewardType, &rc.RewardValue, &rc.MaxUses, &rc.UsedCount, &rc.ExpiresAt,
	)
	if err == sql.ErrNoRows {
		return nil, store.ErrInvalidCode
	}
	if err != nil {
		return nil, err
	}

	if rc.BotID != "" && rc.BotID != botID {
		return nil, store.ErrCodeBotMismatch
	}
	if rc.ExpiresAt > 0 && rc.ExpiresAt <= nowUnix {
		return nil, store.ErrCodeExpired
	}
	if rc.UsedCount >= rc.MaxUses {
		return nil, store.ErrCodeExhausted
	}

	var custBotID, custPlan string
	var custVIPExpires int64
	var custPoints int
	err = tx.QueryRow(`SELECT bot_id, plan, vip_expires_at, points FROM bot_customers WHERE id = ?`, customerID).Scan(
		&custBotID, &custPlan, &custVIPExpires, &custPoints,
	)
	if err != nil {
		return nil, err
	}
	if custBotID != botID {
		return nil, store.ErrCodeBotMismatch
	}

	res, err := tx.Exec(`UPDATE redemption_codes SET used_count = used_count + 1 WHERE id = ? AND used_count < max_uses`, rc.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, store.ErrCodeExhausted
	}

	newPlan := custPlan
	newVIPExpires := custVIPExpires
	newPoints := custPoints

	switch rc.RewardType {
	case "vip_days":
		base := nowUnix
		if custVIPExpires > base {
			base = custVIPExpires
		}
		newPlan = "vip"
		newVIPExpires = base + int64(rc.RewardValue)*86400
		if _, err := tx.Exec(`UPDATE bot_customers SET plan = 'vip', vip_expires_at = ?, last_active_at = ? WHERE id = ?`,
			newVIPExpires, nowUnix, customerID); err != nil {
			return nil, err
		}
	case "points":
		newPoints = custPoints + rc.RewardValue
		if _, err := tx.Exec(`UPDATE bot_customers SET points = points + ?, last_active_at = ? WHERE id = ?`,
			rc.RewardValue, nowUnix, customerID); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported reward_type %q", rc.RewardType)
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &store.RedemptionResult{
		Code:            rc.Code,
		RewardType:      rc.RewardType,
		RewardValue:     rc.RewardValue,
		NewPlan:         newPlan,
		NewVIPExpiresAt: newVIPExpires,
		NewPoints:       newPoints,
	}, nil
}

// --- UsageLogs & Stats ---

func (db *DB) RecordSkillUsage(log *store.SkillUsageLog) error {
	now := log.CreatedAt
	if now <= 0 {
		now = db.now()
	}
	res, err := db.Exec(`INSERT INTO skill_usage_logs
		(bot_id, customer_id, skill_id, skill_slug, trigger_text, status, billed_type, cost_points, latency_ms, error_message, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		log.BotID, log.CustomerID, log.SkillID, log.SkillSlug, log.TriggerText,
		log.Status, log.BilledType, log.CostPoints, log.LatencyMs, log.ErrorMessage, now,
	)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil {
		log.ID = id
	}
	log.CreatedAt = now
	return nil
}

func (db *DB) CountCustomerDailyFreeUsage(botID, customerID, skillID string, dayStartUnix int64) (int, error) {
	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM skill_usage_logs
		WHERE bot_id = ? AND customer_id = ? AND skill_id = ? AND created_at >= ? AND status = 'ok' AND billed_type = 'free'`,
		botID, customerID, skillID, dayStartUnix,
	).Scan(&count)
	return count, err
}

func (db *DB) CountCustomerDailyTotalUsage(botID, customerID, skillID string, dayStartUnix int64) (int, error) {
	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM skill_usage_logs
		WHERE bot_id = ? AND customer_id = ? AND skill_id = ? AND created_at >= ? AND status = 'ok'`,
		botID, customerID, skillID, dayStartUnix,
	).Scan(&count)
	return count, err
}

func (db *DB) ListSkillUsageLogs(userID, botID, customerID, skillID string, limit int) ([]store.SkillUsageLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	where := []string{"bot_id IN (SELECT id FROM bots WHERE user_id = ?)"}
	args := []any{userID}
	if botID != "" {
		where = append(where, "bot_id = ?")
		args = append(args, botID)
	}
	if customerID != "" {
		where = append(where, "customer_id = ?")
		args = append(args, customerID)
	}
	if skillID != "" {
		where = append(where, "skill_id = ?")
		args = append(args, skillID)
	}
	args = append(args, limit)
	rows, err := db.Query(`SELECT id, bot_id, customer_id, skill_id, skill_slug, trigger_text,
		status, billed_type, cost_points, latency_ms, error_message, created_at
		FROM skill_usage_logs WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []store.SkillUsageLog{}
	for rows.Next() {
		var l store.SkillUsageLog
		if err := rows.Scan(&l.ID, &l.BotID, &l.CustomerID, &l.SkillID, &l.SkillSlug, &l.TriggerText,
			&l.Status, &l.BilledType, &l.CostPoints, &l.LatencyMs, &l.ErrorMessage, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (db *DB) GetOverviewStats(userID string, dayStartUnix int64) (*store.OverviewStats, error) {
	stats := &store.OverviewStats{}
	now := db.now()

	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN status = 'connected' THEN 1 ELSE 0 END), 0), COALESCE(SUM(msg_count), 0)
		FROM bots WHERE user_id = ?`, userID).Scan(&stats.TotalBots, &stats.OnlineBots, &stats.TotalMessages); err != nil {
		return nil, err
	}

	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN enabled = 1 THEN 1 ELSE 0 END), 0) FROM skills WHERE `+visibleSkill, userID).
		Scan(&stats.TotalSkills, &stats.EnabledSkills); err != nil {
		return nil, err
	}

	if err := db.QueryRow(`SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN (plan = 'vip' AND vip_expires_at = 0) OR vip_expires_at > ? THEN 1 ELSE 0 END), 0)
		FROM bot_customers WHERE bot_id IN (SELECT id FROM bots WHERE user_id = ?)`, now, userID).
		Scan(&stats.TotalCustomers, &stats.VIPCustomers); err != nil {
		return nil, err
	}

	if err := db.QueryRow(`SELECT COUNT(*) FILTER (WHERE status = 'ok'), COALESCE(SUM(cost_points) FILTER (WHERE status = 'ok'), 0),
		COUNT(*) FILTER (WHERE status = 'denied') FROM skill_usage_logs
		WHERE created_at >= ? AND bot_id IN (SELECT id FROM bots WHERE user_id = ?)`,
		dayStartUnix, userID).Scan(&stats.TodayCalls, &stats.TodayPointsSpent, &stats.TodayDenied); err != nil {
		return nil, err
	}

	if err := db.QueryRow(`SELECT COUNT(*) FROM messages
		WHERE created_at >= ? AND bot_id IN (SELECT id FROM bots WHERE user_id = ?)`,
		dayStartUnix, userID).Scan(&stats.TodayMessages); err != nil {
		return nil, err
	}

	return stats, nil
}
