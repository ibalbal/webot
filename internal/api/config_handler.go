package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
)

// GET /api/config/ai/available_models — returns the configured model list
func (s *Server) handleGetAvailableModels(w http.ResponseWriter, r *http.Request) {
	dbConf, _ := s.Store.ListConfigByPrefix("ai.")
	raw := dbConf["ai.available_models"]
	if raw == "" || !json.Valid([]byte(raw)) {
		raw = "[]"
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(raw))
}

// GET /api/admin/config/ai — get global AI config
func (s *Server) handleGetAIConfig(w http.ResponseWriter, r *http.Request) {
	dbConf, err := s.Store.ListConfigByPrefix("ai.")
	if err != nil {
		jsonError(w, "query failed", http.StatusInternalServerError)
		return
	}
	result := map[string]string{
		"base_url":         dbConf["ai.base_url"],
		"api_key":          maskSecret(dbConf["ai.api_key"]),
		"model":            dbConf["ai.model"],
		"system_prompt":    dbConf["ai.system_prompt"],
		"max_history":      dbConf["ai.max_history"],
		"hide_thinking":    dbConf["ai.hide_thinking"],
		"strip_markdown":   dbConf["ai.strip_markdown"],
		"available_models": dbConf["ai.available_models"],
		"custom_headers":   dbConf["ai.custom_headers"],
	}
	if dbConf["ai.api_key"] != "" {
		result["enabled"] = "true"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

// GET /api/info — public endpoint to check which features are available
func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	globalAI, _ := s.Store.ListConfigByPrefix("ai.")
	storageConfigured := s.Config != nil && (s.Config.StorageEndpoint != "" || s.Config.StoragePath != "")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ai":                   globalAI["ai.api_key"] != "",
		"storage":              storageConfigured,
		"registration_enabled": s.registrationEnabled(),
		"version":              s.Version,
	})
}

// registrationEnabled returns true if public registration is allowed.
// Default is enabled (key absent or != "false").
func (s *Server) registrationEnabled() bool {
	val, err := s.Store.GetConfig("registration.enabled")
	if err != nil || val != "false" {
		return true
	}
	return false
}

// GET /api/admin/config/registration — get registration config
func (s *Server) handleGetRegistrationConfig(w http.ResponseWriter, r *http.Request) {
	enabled, err := s.Store.GetConfig("registration.enabled")
	if err != nil {
		slog.Error("failed to get registration config", "err", err)
	}
	if enabled == "" {
		enabled = "true"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"enabled": enabled,
	})
}

// PUT /api/admin/config/registration — set registration config
func (s *Server) handleSetRegistrationConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled string `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "invalid request", http.StatusBadRequest)
		return
	}
	if req.Enabled != "true" && req.Enabled != "false" {
		jsonError(w, "enabled must be 'true' or 'false'", http.StatusBadRequest)
		return
	}
	if err := s.Store.SetConfig("registration.enabled", req.Enabled); err != nil {
		jsonError(w, "save failed", http.StatusInternalServerError)
		return
	}
	jsonOK(w)
}

func maskSecret(s string) string {
	if len(s) <= 8 {
		return strings.Repeat("*", len(s))
	}
	return s[:4] + strings.Repeat("*", len(s)-8) + s[len(s)-4:]
}
