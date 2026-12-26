package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/openilink/openilink-hub/internal/store"
)

func (s *Server) registerRouterRoutes(protected *http.ServeMux) {
	// Admin: AI Intent Router model config
	protected.HandleFunc("GET /api/admin/config/router", s.requireAdmin(s.handleGetRouterConfig))
	protected.HandleFunc("PUT /api/admin/config/router", s.requireAdmin(s.handleSetRouterConfig))
	protected.HandleFunc("POST /api/admin/config/router/test", s.requireAdmin(s.handleTestRouterConfig))
	protected.HandleFunc("DELETE /api/admin/config/router", s.requireAdmin(s.handleDeleteRouterConfig))

	// Router samples review & fine-tuning dataset export (bot-owner or admin scoped)
	protected.HandleFunc("GET /api/router-samples", s.handleListRouterSamples)
	protected.HandleFunc("GET /api/router-samples/export", s.handleExportRouterSamples)
	protected.HandleFunc("PUT /api/router-samples/{id}", s.handleUpdateRouterSample)
	protected.HandleFunc("DELETE /api/router-samples/{id}", s.handleDeleteRouterSample)
}

func sortedBotIDs(owned map[string]bool) []string {
	ids := make([]string, 0, len(owned))
	for id := range owned {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (s *Server) aggregateRouterStatsForBots(botIDs []string) (*store.RouterSampleStats, error) {
	agg := &store.RouterSampleStats{}
	for _, bid := range botIDs {
		st, err := s.Store.GetRouterSampleStats(bid)
		if err != nil {
			return nil, err
		}
		agg.Total += st.Total
		agg.Verified += st.Verified
		agg.Corrected += st.Corrected
		agg.Unreviewed += st.Unreviewed
		agg.Rejected += st.Rejected
	}
	return agg, nil
}

// GET /api/router-samples?bot_id=&route_source=&label_status=&execution_status=&limit=&offset=
func (s *Server) handleListRouterSamples(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	botID := strings.TrimSpace(q.Get("bot_id"))
	routeSource := strings.TrimSpace(q.Get("route_source"))
	labelStatus := strings.TrimSpace(q.Get("label_status"))
	executionStatus := strings.TrimSpace(q.Get("execution_status"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	owned, isAdmin := s.userOwnedBotSet(r)
	if botID != "" && !isAdmin && !owned[botID] {
		jsonError(w, "forbidden", http.StatusForbidden)
		return
	}

	filter := store.RouterSampleFilter{
		BotID:           botID,
		RouteSource:     routeSource,
		LabelStatus:     labelStatus,
		ExecutionStatus: executionStatus,
		Limit:           limit,
		Offset:          offset,
	}

	if !isAdmin && botID == "" {
		botIDs := sortedBotIDs(owned)
		if len(botIDs) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{
				"samples": []store.RouterSample{},
				"total":   0,
				"stats":   &store.RouterSampleStats{},
			})
			return
		}
		filter.BotIDs = botIDs
		samples, total, err := s.Store.ListRouterSamples(filter)
		if err != nil {
			jsonError(w, "list router samples failed", http.StatusInternalServerError)
			return
		}
		stats, err := s.aggregateRouterStatsForBots(botIDs)
		if err != nil {
			jsonError(w, "load router sample stats failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"samples": samples,
			"total":   total,
			"stats":   stats,
		})
		return
	}

	samples, total, err := s.Store.ListRouterSamples(filter)
	if err != nil {
		jsonError(w, "list router samples failed", http.StatusInternalServerError)
		return
	}
	stats, err := s.Store.GetRouterSampleStats(botID)
	if err != nil {
		jsonError(w, "load router sample stats failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"samples": samples,
		"total":   total,
		"stats":   stats,
	})
}

func parseSampleID(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid sample id")
	}
	return id, nil
}

func isValidRouterLabelStatus(status string) bool {
	switch status {
	case store.RouterLabelVerified,
		store.RouterLabelCorrected,
		store.RouterLabelRejected,
		store.RouterLabelUnreviewed:
		return true
	default:
		return false
	}
}

func compactJSON(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return "", false
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(trimmed)); err != nil {
		return "", false
	}
	return buf.String(), true
}

// PUT /api/router-samples/{id}
func (s *Server) handleUpdateRouterSample(w http.ResponseWriter, r *http.Request) {
	id, err := parseSampleID(r.PathValue("id"))
	if err != nil {
		jsonError(w, "无效的样本 ID", http.StatusBadRequest)
		return
	}

	existing, err := s.Store.GetRouterSample(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "sample not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load sample failed", http.StatusInternalServerError)
		return
	}
	if _, ok := s.ownBotOrError(w, r, existing.BotID); !ok {
		return
	}

	var body struct {
		LabelStatus   string  `json:"label_status"`
		CorrectedJSON *string `json:"corrected_json"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonError(w, "invalid json", http.StatusBadRequest)
		return
	}

	labelStatus := strings.TrimSpace(body.LabelStatus)
	if !isValidRouterLabelStatus(labelStatus) {
		jsonError(w, "label_status 必须是 verified、corrected、rejected 或 unreviewed", http.StatusBadRequest)
		return
	}

	correctedJSON := ""
	if body.CorrectedJSON != nil {
		correctedJSON = strings.TrimSpace(*body.CorrectedJSON)
	}

	if labelStatus == store.RouterLabelCorrected {
		compacted, ok := compactJSON(correctedJSON)
		if !ok || !strings.HasPrefix(compacted, "{") {
			jsonError(w, "标记为 corrected 时必须提供合法的 JSON 对象作为 corrected_json", http.StatusBadRequest)
			return
		}
		correctedJSON = compacted
	} else if correctedJSON != "" {
		compacted, ok := compactJSON(correctedJSON)
		if !ok {
			jsonError(w, "corrected_json 必须是合法的 JSON", http.StatusBadRequest)
			return
		}
		correctedJSON = compacted
	}

	if err := s.Store.UpdateRouterSampleLabel(id, labelStatus, correctedJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "sample not found", http.StatusNotFound)
			return
		}
		jsonError(w, "update sample failed", http.StatusInternalServerError)
		return
	}

	updated, err := s.Store.GetRouterSample(id)
	if err != nil {
		updated = existing
		updated.LabelStatus = labelStatus
		updated.CorrectedJSON = correctedJSON
	}
	writeJSON(w, http.StatusOK, map[string]any{"sample": updated})
}

// DELETE /api/router-samples/{id}
func (s *Server) handleDeleteRouterSample(w http.ResponseWriter, r *http.Request) {
	id, err := parseSampleID(r.PathValue("id"))
	if err != nil {
		jsonError(w, "无效的样本 ID", http.StatusBadRequest)
		return
	}

	existing, err := s.Store.GetRouterSample(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "sample not found", http.StatusNotFound)
			return
		}
		jsonError(w, "load sample failed", http.StatusInternalServerError)
		return
	}
	if _, ok := s.ownBotOrError(w, r, existing.BotID); !ok {
		return
	}

	if err := s.Store.DeleteRouterSample(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			jsonError(w, "sample not found", http.StatusNotFound)
			return
		}
		jsonError(w, "delete sample failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func parseQueryBoolDefault(raw string, defaultVal bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	default:
		return defaultVal
	}
}

type exportChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type exportSkillDescriptor struct {
	Slug         string   `json:"slug"`
	Name         string   `json:"name"`
	Category     string   `json:"category"`
	Description  string   `json:"description"`
	UsageHint    string   `json:"usage_hint"`
	Triggers     []string `json:"triggers"`
	RequireQuery bool     `json:"require_query"`
}

// buildRouterExportSystemPrompt reconstructs a clean, PII-free system prompt
// describing the skills available at routing time.
func buildRouterExportSystemPrompt(availableSkillsJSON string) string {
	var b strings.Builder
	b.WriteString("You are an intent router for a WeChat assistant. ")
	b.WriteString("Analyze the conversation and output a single valid JSON object classifying the user's intent ")
	b.WriteString(`with fields: action ("invoke_skill" | "ai_chat" | "menu" | "reply"), skill_slug, query, reply, confidence.`)
	b.WriteString("\n\nAvailable skills:\n")

	trimmed := strings.TrimSpace(availableSkillsJSON)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		b.WriteString("(none)\n")
	} else {
		var skills []exportSkillDescriptor
		if err := json.Unmarshal([]byte(trimmed), &skills); err == nil && len(skills) > 0 {
			written := 0
			for _, sk := range skills {
				if sk.Slug == "" && sk.Name == "" {
					continue
				}
				written++
				b.WriteString("- ")
				if sk.Slug != "" {
					b.WriteString(sk.Slug)
				} else {
					b.WriteString(sk.Name)
				}
				if sk.Name != "" && sk.Name != sk.Slug {
					b.WriteString(" (")
					b.WriteString(sk.Name)
					b.WriteString(")")
				}
				if sk.Description != "" {
					b.WriteString(": ")
					b.WriteString(sk.Description)
				}
				if sk.UsageHint != "" {
					b.WriteString(" | usage: ")
					b.WriteString(sk.UsageHint)
				}
				if len(sk.Triggers) > 0 {
					b.WriteString(" | triggers: ")
					b.WriteString(strings.Join(sk.Triggers, ", "))
				}
				b.WriteByte('\n')
			}
			if written == 0 {
				b.WriteString("(none)\n")
			}
		} else {
			var names []string
			if err := json.Unmarshal([]byte(trimmed), &names); err == nil && len(names) > 0 {
				for _, name := range names {
					if name = strings.TrimSpace(name); name != "" {
						b.WriteString("- ")
						b.WriteString(name)
						b.WriteByte('\n')
					}
				}
			} else {
				b.WriteString("(none)\n")
			}
		}
	}

	b.WriteString("\nReturn valid JSON only.")
	return b.String()
}

func buildRouterExportRecord(sample store.RouterSample) ([]exportChatMessage, bool) {
	targetRaw := sample.PredictedJSON
	if sample.LabelStatus == store.RouterLabelCorrected && strings.TrimSpace(sample.CorrectedJSON) != "" {
		targetRaw = sample.CorrectedJSON
	}
	targetJSON, ok := compactJSON(targetRaw)
	if !ok {
		return nil, false
	}

	messages := make([]exportChatMessage, 0, 6)
	messages = append(messages, exportChatMessage{
		Role:    "system",
		Content: buildRouterExportSystemPrompt(sample.AvailableSkillsJSON),
	})

	if ctxTrimmed := strings.TrimSpace(sample.ContextJSON); ctxTrimmed != "" && ctxTrimmed != "[]" && ctxTrimmed != "null" {
		var turns []exportChatMessage
		if json.Unmarshal([]byte(ctxTrimmed), &turns) == nil {
			for _, turn := range turns {
				role := strings.ToLower(strings.TrimSpace(turn.Role))
				content := strings.TrimSpace(turn.Content)
				if (role == "user" || role == "assistant") && content != "" {
					messages = append(messages, exportChatMessage{
						Role:    role,
						Content: turn.Content,
					})
				}
			}
		}
	}

	messages = append(messages,
		exportChatMessage{Role: "user", Content: sample.UserInput},
		exportChatMessage{Role: "assistant", Content: targetJSON},
	)
	return messages, true
}

// GET /api/router-samples/export?bot_id=&only_good=true&include_fast_path=true
func (s *Server) handleExportRouterSamples(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	botID := strings.TrimSpace(q.Get("bot_id"))
	onlyGood := parseQueryBoolDefault(q.Get("only_good"), true)
	includeFastPath := parseQueryBoolDefault(q.Get("include_fast_path"), true)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 10000
	}
	if limit > 50000 {
		limit = 50000
	}

	owned, isAdmin := s.userOwnedBotSet(r)
	if botID != "" && !isAdmin && !owned[botID] {
		jsonError(w, "forbidden", http.StatusForbidden)
		return
	}

	var samples []store.RouterSample
	if !isAdmin && botID == "" {
		botIDs := sortedBotIDs(owned)
		remaining := limit
		for _, bid := range botIDs {
			if remaining <= 0 {
				break
			}
			part, err := s.Store.ListExportableRouterSamples(bid, onlyGood, includeFastPath, remaining)
			if err != nil {
				jsonError(w, "export router samples failed", http.StatusInternalServerError)
				return
			}
			samples = append(samples, part...)
			remaining -= len(part)
		}
		sort.SliceStable(samples, func(i, j int) bool {
			if samples[i].CreatedAt != samples[j].CreatedAt {
				return samples[i].CreatedAt > samples[j].CreatedAt
			}
			return samples[i].ID > samples[j].ID
		})
	} else {
		var err error
		samples, err = s.Store.ListExportableRouterSamples(botID, onlyGood, includeFastPath, limit)
		if err != nil {
			jsonError(w, "export router samples failed", http.StatusInternalServerError)
			return
		}
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="webot-router-dataset.jsonl"`)
	w.WriteHeader(http.StatusOK)

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, sample := range samples {
		msgs, ok := buildRouterExportRecord(sample)
		if !ok {
			continue
		}
		if err := enc.Encode(map[string]any{"messages": msgs}); err != nil {
			return
		}
	}
}
