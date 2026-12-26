package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/skill"
	"github.com/openilink/openilink-hub/internal/store"
)

func (s *Server) registerSkillRoutes(protected *http.ServeMux) {
	// Overview stats
	protected.HandleFunc("GET /api/overview/stats", s.handleOverviewStats)

	// Skills CRUD & live simulator
	protected.HandleFunc("GET /api/skills", s.handleListSkills)
	protected.HandleFunc("POST /api/skills", s.handleCreateSkill)
	protected.HandleFunc("PUT /api/skills/{id}", s.handleUpdateSkill)
	protected.HandleFunc("DELETE /api/skills/{id}", s.handleDeleteSkill)
	protected.HandleFunc("POST /api/skills/{id}/test", s.handleTestSkill)

	// Bot skill bindings & menu preview
	protected.HandleFunc("GET /api/bots/{id}/skills", s.handleListBotSkills)
	protected.HandleFunc("PUT /api/bots/{id}/skills/{skillId}", s.handleSetBotSkill)
	protected.HandleFunc("GET /api/bots/{id}/menu-preview", s.handleBotMenuPreview)
	protected.HandleFunc("POST /api/bots/{id}/route-test", s.handleBotRouteTest)

	// Customers
	protected.HandleFunc("GET /api/customers", s.handleListCustomers)
	protected.HandleFunc("PUT /api/customers/{id}", s.handleUpdateCustomer)

	// Redemption codes
	protected.HandleFunc("GET /api/redemption-codes", s.handleListRedemptionCodes)
	protected.HandleFunc("POST /api/redemption-codes/batch", s.handleBatchCreateRedemptionCodes)
	protected.HandleFunc("DELETE /api/redemption-codes/{id}", s.handleDeleteRedemptionCode)

	// Skill usage logs
	protected.HandleFunc("GET /api/skill-usage", s.handleListSkillUsage)
}

type apiSkillTrigger struct {
	Mode    string `json:"mode"`
	Pattern string `json:"pattern"`
}

type apiSkillDTO struct {
	ID              string            `json:"id"`
	Slug            string            `json:"slug"`
	Name            string            `json:"name"`
	Category        string            `json:"category"`
	Description     string            `json:"description"`
	UsageHint       string            `json:"usage_hint"`
	Kind            string            `json:"kind"`
	BuiltinKey      string            `json:"builtin_key,omitempty"`
	Triggers        []apiSkillTrigger `json:"triggers"`
	EndpointURL     string            `json:"endpoint_url,omitempty"`
	HasSecret       bool              `json:"has_secret"`
	CanEdit         bool              `json:"can_edit"`
	TimeoutSec      int               `json:"timeout_sec,omitempty"`
	AllowPrivateNet bool              `json:"allow_private_net,omitempty"`
	ExtraConfig     map[string]any    `json:"extra_config,omitempty"`
	TemplateBody    string            `json:"template_body,omitempty"`
	AccessLevel     string            `json:"access_level"`
	DailyFreeLimit  int               `json:"daily_free_limit"`
	VIPDailyLimit   int               `json:"vip_daily_limit"`
	CostPoints      int               `json:"cost_points"`
	DenyReply       string            `json:"deny_reply"`
	RequireQuery    bool              `json:"require_query"`
	SortOrder       int               `json:"sort_order"`
	Enabled         bool              `json:"enabled"`
	ShowInMenu      bool              `json:"show_in_menu"`
	CreatedAt       int64             `json:"created_at"`
	UpdatedAt       int64             `json:"updated_at"`
}

func toAPISkillDTO(sk store.Skill, admin bool) apiSkillDTO {
	cfg := parseStoredConfig(sk.Config)
	// Shared builtins never expose private integration fields.
	if sk.SkillType == skill.SkillTypeBuiltin {
		cfg = skillStoredConfig{}
	}
	rules := decodeTriggerRules(sk.Triggers)
	triggers := make([]apiSkillTrigger, 0, len(rules))
	for _, r := range rules {
		triggers = append(triggers, apiSkillTrigger{Mode: r.Type, Pattern: r.Value})
	}
	dto := apiSkillDTO{
		ID:              sk.ID,
		Slug:            sk.Slug,
		Name:            sk.Name,
		Category:        sk.Category,
		Description:     sk.Description,
		UsageHint:       sk.UsageHint,
		Kind:            sk.SkillType,
		Triggers:        triggers,
		EndpointURL:     cfg.URL,
		HasSecret:       cfg.Secret != "",
		CanEdit:         admin || sk.SkillType != skill.SkillTypeBuiltin,
		TimeoutSec:      cfg.TimeoutSec,
		AllowPrivateNet: admin && cfg.AllowPrivateNet,
		ExtraConfig:     cfg.ExtraConfig,
		TemplateBody:    cfg.TemplateBody,
		AccessLevel:     sk.AccessLevel,
		DailyFreeLimit:  sk.DailyFreeLimit,
		VIPDailyLimit:   sk.VIPDailyLimit,
		CostPoints:      sk.CostPoints,
		DenyReply:       sk.DenyReply,
		RequireQuery:    sk.RequireQuery,
		SortOrder:       sk.SortOrder,
		Enabled:         sk.Enabled,
		ShowInMenu:      sk.ShowInMenu,
		CreatedAt:       sk.CreatedAt,
		UpdatedAt:       sk.UpdatedAt,
	}
	if sk.SkillType == skill.SkillTypeBuiltin {
		dto.BuiltinKey = sk.Slug
	}
	if dto.TimeoutSec <= 0 && sk.SkillType == skill.SkillTypeHTTP {
		dto.TimeoutSec = 10
	}
	return dto
}

type apiSkillPayload struct {
	Slug            *string            `json:"slug"`
	Name            *string            `json:"name"`
	Category        *string            `json:"category"`
	Description     *string            `json:"description"`
	UsageHint       *string            `json:"usage_hint"`
	Kind            *string            `json:"kind"`
	SkillType       *string            `json:"skill_type"`
	Triggers        *[]apiSkillTrigger `json:"triggers"`
	EndpointURL     *string            `json:"endpoint_url"`
	Secret          *string            `json:"secret"`
	ClearSecret     bool               `json:"clear_secret"`
	TimeoutSec      *int               `json:"timeout_sec"`
	AllowPrivateNet *bool              `json:"allow_private_net"`
	ExtraConfig     json.RawMessage    `json:"extra_config"`
	TemplateBody    *string            `json:"template_body"`
	AccessLevel     *string            `json:"access_level"`
	DailyFreeLimit  *int               `json:"daily_free_limit"`
	VIPDailyLimit   *int               `json:"vip_daily_limit"`
	CostPoints      *int               `json:"cost_points"`
	DenyReply       *string            `json:"deny_reply"`
	RequireQuery    *bool              `json:"require_query"`
	SortOrder       *int               `json:"sort_order"`
	Enabled         *bool              `json:"enabled"`
	ShowInMenu      *bool              `json:"show_in_menu"`
}

func parseExtraConfigRaw(raw json.RawMessage) (map[string]any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	// Support JSON string containing serialized JSON object as well.
	if strings.HasPrefix(trimmed, `"`) {
		var inner string
		if err := json.Unmarshal(raw, &inner); err != nil {
			return nil, fmt.Errorf("invalid extra_config")
		}
		inner = strings.TrimSpace(inner)
		if inner == "" {
			return nil, nil
		}
		trimmed = inner
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return nil, fmt.Errorf("extra_config must be a JSON object")
	}
	return m, nil
}

func slugify(input string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(input)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "skill-" + uuid.NewString()[:8]
	}
	return s
}

func applySkillPayload(sk *store.Skill, p apiSkillPayload, isCreate bool) error {
	cfg := parseStoredConfig(sk.Config)

	if p.Name != nil {
		sk.Name = strings.TrimSpace(*p.Name)
	}
	if sk.Name == "" {
		return errors.New("技能名称不能为空")
	}

	kind := sk.SkillType
	if p.Kind != nil && strings.TrimSpace(*p.Kind) != "" {
		kind = strings.TrimSpace(*p.Kind)
	} else if p.SkillType != nil && strings.TrimSpace(*p.SkillType) != "" {
		kind = strings.TrimSpace(*p.SkillType)
	}
	if kind == "" {
		kind = skill.SkillTypeHTTP
	}
	if kind == skill.SkillTypeBuiltin && (isCreate || sk.SkillType != skill.SkillTypeBuiltin) {
		return errors.New("不支持手工创建 builtin 类型技能")
	}
	if !isCreate && sk.SkillType == skill.SkillTypeBuiltin && kind != skill.SkillTypeBuiltin {
		return errors.New("不能更改内置技能的类型")
	}
	switch kind {
	case skill.SkillTypeBuiltin, skill.SkillTypeHTTP, skill.SkillTypeTemplate:
		sk.SkillType = kind
	default:
		return errors.New("技能类型必须是 http 或 template")
	}

	if p.Slug != nil && strings.TrimSpace(*p.Slug) != "" {
		if !isCreate && sk.SkillType == skill.SkillTypeBuiltin && strings.TrimSpace(*p.Slug) != sk.Slug {
			return errors.New("不能更改内置技能的标识")
		}
		sk.Slug = strings.TrimSpace(*p.Slug)
	}
	if sk.Slug == "" {
		sk.Slug = slugify(sk.Name)
	}

	if sk.SkillType != skill.SkillTypeBuiltin && (sk.Slug == "ai-control" || sk.Slug == "ai-chat") {
		return errors.New("不能使用内置技能标识")
	}
	if p.Category != nil {
		sk.Category = strings.TrimSpace(*p.Category)
	}
	if sk.Category == "" {
		sk.Category = "常用功能"
	}
	if p.Description != nil {
		sk.Description = strings.TrimSpace(*p.Description)
	}
	if p.UsageHint != nil {
		sk.UsageHint = strings.TrimSpace(*p.UsageHint)
	}

	if p.Triggers != nil {
		rules := make([]skill.TriggerRule, 0, len(*p.Triggers))
		for _, t := range *p.Triggers {
			rule := skill.TriggerRule{
				Type:  strings.ToLower(strings.TrimSpace(t.Mode)),
				Value: strings.TrimSpace(t.Pattern),
			}
			if rule.Value == "" {
				continue
			}
			if err := skill.ValidateTriggerRule(rule); err != nil {
				return fmt.Errorf("触发词无效 (%s): %w", rule.Value, err)
			}
			rules = append(rules, rule)
		}
		sk.Triggers = encodeTriggerRules(rules)
	}

	if p.AccessLevel != nil && strings.TrimSpace(*p.AccessLevel) != "" {
		lvl := strings.TrimSpace(*p.AccessLevel)
		switch lvl {
		case skill.AccessOwner, skill.AccessAll, skill.AccessVIP:
			sk.AccessLevel = lvl
		default:
			return errors.New("访问级别必须是 owner / all / vip")
		}
	}
	if sk.AccessLevel == "" {
		sk.AccessLevel = skill.AccessAll
	}
	if p.DailyFreeLimit != nil {
		if *p.DailyFreeLimit < 0 {
			return errors.New("每日免费次数不能为负数")
		}
		sk.DailyFreeLimit = *p.DailyFreeLimit
	}
	if p.VIPDailyLimit != nil {
		if *p.VIPDailyLimit < 0 {
			return errors.New("VIP每日上限不能为负数")
		}
		sk.VIPDailyLimit = *p.VIPDailyLimit
	}
	if p.CostPoints != nil {
		if *p.CostPoints < 0 {
			return errors.New("单次消耗积分不能为负数")
		}
		sk.CostPoints = *p.CostPoints
	}
	if p.DenyReply != nil {
		sk.DenyReply = strings.TrimSpace(*p.DenyReply)
	}
	if p.RequireQuery != nil {
		sk.RequireQuery = *p.RequireQuery
	} else if isCreate && sk.SkillType == skill.SkillTypeHTTP {
		sk.RequireQuery = true
	}
	if p.SortOrder != nil {
		sk.SortOrder = *p.SortOrder
	} else if isCreate && sk.SortOrder == 0 {
		sk.SortOrder = 100
	}
	if p.Enabled != nil {
		sk.Enabled = *p.Enabled
	} else if isCreate {
		sk.Enabled = true
	}
	if p.ShowInMenu != nil {
		sk.ShowInMenu = *p.ShowInMenu
	} else if isCreate {
		sk.ShowInMenu = true
	}

	newSecret := ""
	if p.Secret != nil {
		newSecret = strings.TrimSpace(*p.Secret)
	}
	if p.ClearSecret && newSecret != "" {
		return errors.New("不能同时清除并替换签名密钥")
	}
	if p.EndpointURL != nil && cfg.URL != strings.TrimSpace(*p.EndpointURL) {
		if cfg.Secret != "" && newSecret == "" && !p.ClearSecret {
			return errors.New("更换接口地址时，请重新输入签名密钥或明确清除原密钥")
		}
		cfg.Headers = nil
		cfg.URL = strings.TrimSpace(*p.EndpointURL)
	}
	if p.ClearSecret || newSecret != "" {
		cfg.Secret = newSecret
	}
	if p.TimeoutSec != nil {
		cfg.TimeoutSec = *p.TimeoutSec
	}
	if p.AllowPrivateNet != nil {
		cfg.AllowPrivateNet = *p.AllowPrivateNet
	}
	if len(p.ExtraConfig) > 0 {
		extra, err := parseExtraConfigRaw(p.ExtraConfig)
		if err != nil {
			return err
		}
		cfg.ExtraConfig = extra
	}
	if p.TemplateBody != nil {
		cfg.TemplateBody = *p.TemplateBody
	}

	if sk.SkillType == skill.SkillTypeHTTP {
		if cfg.URL == "" {
			return errors.New("HTTP 技能必须填写接口地址 (endpoint_url)")
		}
		u, err := url.Parse(cfg.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return errors.New("接口地址必须是合法的 http:// 或 https:// URL")
		}
		if cfg.TimeoutSec <= 0 {
			cfg.TimeoutSec = 10
		}
		if cfg.TimeoutSec > 30 {
			cfg.TimeoutSec = 30
		}
	}
	if sk.SkillType == skill.SkillTypeTemplate && strings.TrimSpace(cfg.TemplateBody) == "" {
		return errors.New("模板技能必须填写回复内容 (template_body)")
	}

	rawCfg, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	sk.Config = rawCfg
	return nil
}

func (s *Server) skillAdmin(r *http.Request) bool {
	return isSkillAdmin(s.Store, auth.UserIDFromContext(r.Context()))
}

func (s *Server) allowSkillChange(w http.ResponseWriter, r *http.Request, sk *store.Skill, p *apiSkillPayload) bool {
	if s.skillAdmin(r) {
		return true
	}
	if sk.SkillType == skill.SkillTypeBuiltin {
		jsonError(w, "仅管理员可以修改内置技能，请在自己的机器人上配置开关", http.StatusForbidden)
		return false
	}
	if p.AllowPrivateNet != nil && *p.AllowPrivateNet {
		jsonError(w, "仅管理员可以允许内网访问", http.StatusForbidden)
		return false
	}
	disabled := false
	p.AllowPrivateNet = &disabled
	return true
}

func (s *Server) handleListSkills(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.ListSkills(auth.UserIDFromContext(r.Context()))
	if err != nil {
		jsonError(w, "list skills failed", http.StatusInternalServerError)
		return
	}
	admin := s.skillAdmin(r)
	out := make([]apiSkillDTO, 0, len(items))
	for _, sk := range items {
		out = append(out, toAPISkillDTO(sk, admin))
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": out})
}

func (s *Server) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var payload apiSkillPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	sk := &store.Skill{}
	if !s.allowSkillChange(w, r, sk, &payload) {
		return
	}
	if err := applySkillPayload(sk, payload, true); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	created, err := s.Store.CreateSkill(auth.UserIDFromContext(r.Context()), sk)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			jsonError(w, "技能标识 (slug) 已存在", http.StatusConflict)
			return
		}
		jsonError(w, "create skill failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"skill": toAPISkillDTO(*created, s.skillAdmin(r))})
}

func (s *Server) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.Store.GetSkill(auth.UserIDFromContext(r.Context()), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "skill not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load skill failed", http.StatusInternalServerError)
		return
	}
	var payload apiSkillPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if !s.allowSkillChange(w, r, existing, &payload) {
		return
	}
	if err := applySkillPayload(existing, payload, false); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Store.UpdateSkill(auth.UserIDFromContext(r.Context()), existing); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			jsonError(w, "技能标识 (slug) 已存在", http.StatusConflict)
			return
		}
		jsonError(w, "update skill failed", http.StatusInternalServerError)
		return
	}
	updated, err := s.Store.GetSkill(auth.UserIDFromContext(r.Context()), id)
	if err != nil {
		updated = existing
	}
	writeJSON(w, http.StatusOK, map[string]any{"skill": toAPISkillDTO(*updated, s.skillAdmin(r))})
}

func (s *Server) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.Store.GetSkill(auth.UserIDFromContext(r.Context()), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "skill not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load skill failed", http.StatusInternalServerError)
		return
	}
	if existing.SkillType == skill.SkillTypeBuiltin {
		jsonError(w, "内置技能不支持删除，可在开关中停用", http.StatusBadRequest)
		return
	}
	if err := s.Store.DeleteSkill(auth.UserIDFromContext(r.Context()), id); err != nil {
		jsonError(w, "delete skill failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTestSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sk, err := s.Store.GetSkill(auth.UserIDFromContext(r.Context()), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "skill not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load skill failed", http.StatusInternalServerError)
		return
	}
	var body struct {
		Query   string `json:"query"`
		Trigger string `json:"trigger"`
		IsOwner bool   `json:"is_owner"`
		IsVIP   bool   `json:"is_vip"`
		Points  int    `json:"points"`
		BotID   string `json:"bot_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.BotID != "" {
		if _, ok := s.ownBotOrError(w, r, body.BotID); !ok {
			return
		}
	}
	engSkill := storeSkillToEngine(*sk)
	if engSkill.HTTPConfig != nil && !s.skillAdmin(r) {
		engSkill.HTTPConfig.AllowPrivateNet = false
	}
	trigger := strings.TrimSpace(body.Trigger)
	if trigger == "" && len(engSkill.Triggers) > 0 {
		trigger = engSkill.Triggers[0].Value
	}
	rawContent := strings.TrimSpace(body.Query)
	if trigger != "" && rawContent != "" {
		rawContent = trigger + " " + rawContent
	} else if trigger != "" {
		rawContent = trigger
	}
	plan := skill.PlanFree
	if body.IsVIP {
		plan = skill.PlanVIP
	}
	res := s.skillEngine().TestSkill(r.Context(), engSkill, skill.TestRequest{
		BotID:      body.BotID,
		SenderID:   "test-simulator",
		IsOwner:    body.IsOwner,
		Plan:       plan,
		IsVIP:      body.IsVIP,
		Points:     body.Points,
		Trigger:    trigger,
		Query:      body.Query,
		RawContent: rawContent,
		MsgType:    "text",
	})
	status := "ok"
	if !res.OK {
		status = "error"
	} else if !res.Response.Consume {
		status = "no_charge"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reply":      res.Response.Reply,
		"consume":    res.Response.Consume,
		"status":     status,
		"latency_ms": res.LatencyMs,
		"error":      res.Error,
	})
}

func (s *Server) ownBotOrError(w http.ResponseWriter, r *http.Request, botID string) (*store.Bot, bool) {
	userID := auth.UserIDFromContext(r.Context())
	b, err := s.Store.GetBot(botID)
	if err != nil || b == nil {
		jsonError(w, "bot not found", http.StatusNotFound)
		return nil, false
	}
	if b.UserID != userID {
		jsonError(w, "forbidden", http.StatusForbidden)
		return nil, false
	}
	return b, true
}

func (s *Server) handleListBotSkills(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	b, ok := s.ownBotOrError(w, r, botID)
	if !ok {
		return
	}
	effective, err := s.Store.ListEffectiveBotSkills(botID)
	if err != nil {
		jsonError(w, "list bot skills failed", http.StatusInternalServerError)
		return
	}
	allSkills, err := s.Store.ListSkills(auth.UserIDFromContext(r.Context()))
	if err != nil {
		jsonError(w, "list skills failed", http.StatusInternalServerError)
		return
	}
	globalEnabled := make(map[string]bool, len(allSkills))
	for _, sk := range allSkills {
		globalEnabled[sk.ID] = sk.Enabled
	}

	type botSkillResp struct {
		BotID         string      `json:"bot_id"`
		SkillID       string      `json:"skill_id"`
		Enabled       bool        `json:"enabled"`
		GlobalEnabled bool        `json:"global_enabled"`
		Name          string      `json:"name"`
		Category      string      `json:"category"`
		Kind          string      `json:"kind"`
		Description   string      `json:"description"`
		AccessLevel   string      `json:"access_level"`
		ShowInMenu    bool        `json:"show_in_menu"`
		SortOrder     int         `json:"sort_order"`
		Skill         apiSkillDTO `json:"skill"`
	}
	admin := s.skillAdmin(r)
	out := make([]botSkillResp, 0, len(effective))
	for _, eff := range effective {
		enabled := eff.Enabled
		if eff.Slug == "ai-control" {
			enabled = enabled && b.AIControlEnabled
		}
		dto := toAPISkillDTO(eff.Skill, admin)
		out = append(out, botSkillResp{
			BotID:         botID,
			SkillID:       eff.ID,
			Enabled:       enabled,
			GlobalEnabled: globalEnabled[eff.ID],
			Name:          eff.Name,
			Category:      eff.Category,
			Kind:          eff.SkillType,
			Description:   eff.Description,
			AccessLevel:   eff.AccessLevel,
			ShowInMenu:    eff.ShowInMenu,
			SortOrder:     eff.SortOrder,
			Skill:         dto,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"skills": out})
}

func (s *Server) handleSetBotSkill(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	skillID := r.PathValue("skillId")
	if _, ok := s.ownBotOrError(w, r, botID); !ok {
		return
	}
	sk, err := s.Store.GetSkill(auth.UserIDFromContext(r.Context()), skillID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "skill not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load skill failed", http.StatusInternalServerError)
		return
	}
	var body struct {
		Enabled        *bool `json:"enabled"`
		ShowInMenu     *bool `json:"show_in_menu"`
		SortOrder      *int  `json:"sort_order"`
		DailyFreeLimit *int  `json:"daily_free_limit"`
		VIPDailyLimit  *int  `json:"vip_daily_limit"`
		CostPoints     *int  `json:"cost_points"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	bs := &store.BotSkill{
		BotID:          botID,
		SkillID:        skillID,
		Enabled:        body.Enabled,
		ShowInMenu:     body.ShowInMenu,
		SortOrder:      body.SortOrder,
		DailyFreeLimit: body.DailyFreeLimit,
		VIPDailyLimit:  body.VIPDailyLimit,
		CostPoints:     body.CostPoints,
	}
	if err := s.Store.UpsertBotSkill(bs); err != nil {
		jsonError(w, "update bot skill failed", http.StatusInternalServerError)
		return
	}
	if sk.Slug == "ai-control" && body.Enabled != nil {
		_ = s.Store.UpdateBotAIControlEnabled(botID, *body.Enabled)
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot_skill": bs})
}

func (s *Server) handleBotMenuPreview(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	b, ok := s.ownBotOrError(w, r, botID)
	if !ok {
		return
	}
	role := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("role")))
	if role != "vip" && role != "owner" {
		role = "free"
	}
	menu, err := s.buildBotMenuPreview(r.Context(), b, role)
	if err != nil {
		jsonError(w, "build menu preview failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"menu": menu})
}

func (s *Server) handleBotRouteTest(w http.ResponseWriter, r *http.Request) {
	botID := r.PathValue("id")
	b, ok := s.ownBotOrError(w, r, botID)
	if !ok {
		return
	}
	var body struct {
		Content string `json:"content"`
		Role    string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		jsonError(w, "请输入要测试的自然语言内容", http.StatusBadRequest)
		return
	}
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role != "vip" && role != "owner" {
		role = "free"
	}
	adapter := &skillStoreAdapter{store: s.Store}
	effSkills, err := adapter.ListBotEffectiveSkills(r.Context(), b.ID)
	if err != nil {
		jsonError(w, "list bot skills failed", http.StatusInternalServerError)
		return
	}
	botCfg := skill.BotConfig{
		BotID:         b.ID,
		OwnerSenderID: extractBotOwnerSenderID(b),
		MenuHeader:    b.MenuHeader,
		MenuFooter:    b.MenuFooter,
		FallbackMode:  skill.FallbackAIRouter,
		FallbackReply: b.FallbackReply,
	}
	user := skill.ExecuteUser{
		CustomerID: "sim-customer",
		SenderID:   "sim-sender",
		IsOwner:    role == "owner",
		Plan:       skill.PlanFree,
		IsVIP:      role == "vip",
		Points:     10,
	}
	if role == "vip" {
		user.Plan = skill.PlanVIP
	}
	decision, source, err := s.skillEngine().SimulateRoute(r.Context(), botCfg, effSkills, user, content)
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"route_source": source,
		"action":       decision.Action,
		"skill_slug":   decision.SkillSlug,
		"query":        decision.Query,
		"code":         decision.Code,
		"reply":        decision.Reply,
		"confidence":   decision.Confidence,
		"model":        decision.Model,
		"latency_ms":   decision.LatencyMs,
		"error":        errMsg,
	})
}

type apiCustomerDTO struct {
	ID           string `json:"id"`
	BotID        string `json:"bot_id"`
	SenderID     string `json:"sender_id"`
	Plan         string `json:"plan"`
	VIPExpiresAt int64  `json:"vip_expires_at"`
	Points       int    `json:"points"`
	Blocked      bool   `json:"blocked"`
	Remark       string `json:"remark"`
	LastActiveAt int64  `json:"last_active_at"`
	CreatedAt    int64  `json:"created_at"`
}

func toAPICustomerDTO(c store.BotCustomer) apiCustomerDTO {
	return apiCustomerDTO{
		ID:           c.ID,
		BotID:        c.BotID,
		SenderID:     c.SenderID,
		Plan:         c.Plan,
		VIPExpiresAt: c.VIPExpiresAt,
		Points:       c.Points,
		Blocked:      c.Blocked,
		Remark:       c.Remark,
		LastActiveAt: c.LastActiveAt,
		CreatedAt:    c.FirstSeenAt,
	}
}

func (s *Server) userOwnedBotSet(r *http.Request) map[string]bool {
	bots, _ := s.Store.ListBotsByUser(auth.UserIDFromContext(r.Context()))
	set := make(map[string]bool, len(bots))
	for _, b := range bots {
		set[b.ID] = true
	}
	return set
}

func (s *Server) handleListCustomers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	botID := strings.TrimSpace(q.Get("bot_id"))
	query := strings.TrimSpace(q.Get("q"))
	plan := strings.TrimSpace(q.Get("plan"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	if botID != "" {
		if _, ok := s.ownBotOrError(w, r, botID); !ok {
			return
		}
	}

	items, total, err := s.Store.ListCustomers(auth.UserIDFromContext(r.Context()), botID, query, plan, limit, offset)
	if err != nil {
		jsonError(w, "list customers failed", http.StatusInternalServerError)
		return
	}
	out := make([]apiCustomerDTO, 0, len(items))
	for _, c := range items {
		out = append(out, toAPICustomerDTO(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"customers": out, "total": total})
}

func (s *Server) handleUpdateCustomer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.Store.GetCustomer(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "customer not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load customer failed", http.StatusInternalServerError)
		return
	}
	if _, ok := s.ownBotOrError(w, r, existing.BotID); !ok {
		return
	}
	var patch store.CustomerPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if patch.Plan != nil && *patch.Plan != "free" && *patch.Plan != "vip" {
		jsonError(w, "plan 必须是 free 或 vip", http.StatusBadRequest)
		return
	}
	if patch.Points != nil && *patch.Points < 0 {
		jsonError(w, "积分不能为负数", http.StatusBadRequest)
		return
	}
	if err := s.Store.UpdateCustomer(id, patch); err != nil {
		jsonError(w, "update customer failed", http.StatusInternalServerError)
		return
	}
	updated, err := s.Store.GetCustomer(id)
	if err != nil {
		updated = existing
	}
	writeJSON(w, http.StatusOK, map[string]any{"customer": toAPICustomerDTO(*updated)})
}

const codeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

func generateRandomCode(prefix string) string {
	seg := func(n int) string {
		b := make([]byte, n)
		max := big.NewInt(int64(len(codeAlphabet)))
		for i := range b {
			num, err := rand.Int(rand.Reader, max)
			if err != nil {
				b[i] = codeAlphabet[0]
				continue
			}
			b[i] = codeAlphabet[num.Int64()]
		}
		return string(b)
	}
	cleanPrefix := strings.ToUpper(strings.TrimSpace(prefix))
	if cleanPrefix != "" {
		return cleanPrefix + "-" + seg(4) + "-" + seg(4)
	}
	return seg(4) + "-" + seg(4) + "-" + seg(4)
}

func (s *Server) handleListRedemptionCodes(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	botID := strings.TrimSpace(q.Get("bot_id"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	if botID != "" {
		if _, ok := s.ownBotOrError(w, r, botID); !ok {
			return
		}
	}
	codes, total, err := s.Store.ListRedemptionCodes(auth.UserIDFromContext(r.Context()), botID, limit, offset)
	if err != nil {
		jsonError(w, "list redemption codes failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes, "total": total})
}

func (s *Server) handleBatchCreateRedemptionCodes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Count       int    `json:"count"`
		Prefix      string `json:"prefix"`
		BotID       string `json:"bot_id"`
		RewardType  string `json:"reward_type"`
		RewardValue int    `json:"reward_value"`
		MaxUses     int    `json:"max_uses"`
		ExpiresAt   int64  `json:"expires_at"`
		Note        string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}
	if body.Count <= 0 {
		body.Count = 1
	}
	if body.Count > 200 {
		jsonError(w, "单次最多生成 200 个卡密", http.StatusBadRequest)
		return
	}
	if body.RewardType != skill.CodeTypeVIPDays && body.RewardType != skill.CodeTypePoints {
		jsonError(w, "reward_type 必须是 vip_days 或 points", http.StatusBadRequest)
		return
	}
	if body.RewardValue <= 0 {
		jsonError(w, "reward_value 必须大于 0", http.StatusBadRequest)
		return
	}
	if body.MaxUses <= 0 {
		body.MaxUses = 1
	}
	if body.BotID != "" {
		if _, ok := s.ownBotOrError(w, r, body.BotID); !ok {
			return
		}
	}

	codes := make([]store.RedemptionCode, 0, body.Count)
	seen := make(map[string]bool, body.Count)
	for len(codes) < body.Count {
		c := generateRandomCode(body.Prefix)
		if seen[c] {
			continue
		}
		seen[c] = true
		codes = append(codes, store.RedemptionCode{
			ID:          uuid.NewString(),
			BotID:       strings.TrimSpace(body.BotID),
			Code:        c,
			RewardType:  body.RewardType,
			RewardValue: body.RewardValue,
			MaxUses:     body.MaxUses,
			ExpiresAt:   body.ExpiresAt,
			Note:        strings.TrimSpace(body.Note),
		})
	}
	created, err := s.Store.CreateRedemptionCodes(auth.UserIDFromContext(r.Context()), codes)
	if err != nil {
		jsonError(w, "create redemption codes failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"codes": created})
}

func (s *Server) handleDeleteRedemptionCode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.DeleteRedemptionCode(auth.UserIDFromContext(r.Context()), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "redemption code not found", http.StatusNotFound)
			return
		}
		jsonError(w, "delete redemption code failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListSkillUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	botID := strings.TrimSpace(q.Get("bot_id"))
	customerID := strings.TrimSpace(q.Get("customer_id"))
	skillID := strings.TrimSpace(q.Get("skill_id"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if botID != "" {
		if _, ok := s.ownBotOrError(w, r, botID); !ok {
			return
		}
	}
	logs, err := s.Store.ListSkillUsageLogs(auth.UserIDFromContext(r.Context()), botID, customerID, skillID, limit)
	if err != nil {
		jsonError(w, "list usage logs failed", http.StatusInternalServerError)
		return
	}

	// Build lightweight lookup maps for skill_name and sender_id enrichment.
	skillNames := map[string]string{}
	if allSkills, err := s.Store.ListSkills(auth.UserIDFromContext(r.Context())); err == nil {
		for _, sk := range allSkills {
			skillNames[sk.ID] = sk.Name
		}
	}
	senderCache := map[string]string{}
	resolveSender := func(botID, cid string) string {
		if cid == "" {
			return ""
		}
		if v, ok := senderCache[cid]; ok {
			return v
		}
		if c, err := s.Store.GetCustomer(cid); err == nil && c != nil && c.BotID == botID {
			senderCache[cid] = c.SenderID
			return c.SenderID
		}
		senderCache[cid] = ""
		return ""
	}

	type apiUsageLog struct {
		ID         string `json:"id"`
		BotID      string `json:"bot_id"`
		CustomerID string `json:"customer_id"`
		SenderID   string `json:"sender_id"`
		SkillID    string `json:"skill_id"`
		SkillName  string `json:"skill_name"`
		Trigger    string `json:"trigger"`
		Status     string `json:"status"`
		BilledType string `json:"billed_type"`
		CostPoints int    `json:"cost_points"`
		LatencyMs  int64  `json:"latency_ms"`
		Error      string `json:"error,omitempty"`
		CreatedAt  int64  `json:"created_at"`
	}
	out := make([]apiUsageLog, 0, len(logs))
	for _, l := range logs {
		name := skillNames[l.SkillID]
		if name == "" {
			name = l.SkillSlug
		}
		out = append(out, apiUsageLog{
			ID:         strconv.FormatInt(l.ID, 10),
			BotID:      l.BotID,
			CustomerID: l.CustomerID,
			SenderID:   resolveSender(l.BotID, l.CustomerID),
			SkillID:    l.SkillID,
			SkillName:  name,
			Trigger:    l.TriggerText,
			Status:     l.Status,
			BilledType: l.BilledType,
			CostPoints: l.CostPoints,
			LatencyMs:  l.LatencyMs,
			Error:      l.ErrorMessage,
			CreatedAt:  l.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": out})
}

func (s *Server) handleOverviewStats(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromContext(r.Context())
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()

	stats, err := s.Store.GetOverviewStats(userID, dayStart)
	if err != nil {
		jsonError(w, "load overview stats failed", http.StatusInternalServerError)
		return
	}

	// Count live online bots from BotManager if available.
	botsOnline := stats.OnlineBots
	if s.BotManager != nil {
		if bots, err := s.Store.ListBotsByUser(userID); err == nil {
			liveOnline := 0
			for _, b := range bots {
				if inst, ok := s.BotManager.GetInstance(b.ID); ok {
					if inst.Status() == "connected" {
						liveOnline++
					}
				} else if b.Status == "connected" {
					liveOnline++
				}
			}
			botsOnline = liveOnline
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"bots_total":      stats.TotalBots,
		"bots_online":     botsOnline,
		"skills_enabled":  stats.EnabledSkills,
		"customers_total": stats.TotalCustomers,
		"customers_vip":   stats.VIPCustomers,
		"today_calls":     stats.TodayCalls,
		"today_denied":    stats.TodayDenied,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
