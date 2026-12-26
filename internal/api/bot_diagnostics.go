package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/provider"
)

type jobStatistics interface {
	SendJobStats(context.Context, string) (map[string]int64, error)
}

func (s *Server) handleBotDiagnostics(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.GetBot(r.PathValue("id"))
	if err != nil || b == nil || b.UserID != auth.UserIDFromContext(r.Context()) {
		jsonError(w, "not found", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	config, err := s.Store.ListConfigByPrefix("ai.")
	if err != nil {
		jsonError(w, "cannot load AI readiness", http.StatusInternalServerError)
		return
	}
	result := map[string]any{
		"observed_at":      time.Now().Unix(),
		"status":           b.Status,
		"poll":             provider.Health{State: "unavailable"},
		"ai":               map[string]any{"enabled": b.AIEnabled, "configured": config["ai.api_key"] != ""},
		"queues_available": false,
	}
	if s.BotManager != nil {
		if inst, ok := s.BotManager.GetInstance(b.ID); ok {
			result["status"] = inst.Status()
			settings := inst.AISettings()
			result["ai"] = map[string]any{"enabled": settings.Enabled, "configured": config["ai.api_key"] != ""}
			if reporter, ok := inst.Provider.(provider.HealthReporter); ok {
				result["poll"] = reporter.Health()
			}
		}
	}
	if statistics, ok := s.Store.(jobStatistics); ok {
		sends, err := statistics.SendJobStats(ctx, b.ID)
		if err != nil {
			jsonError(w, "cannot load send task counts", http.StatusInternalServerError)
			return
		}
		result["queues_available"] = true
		result["send_jobs"] = sends
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(result)
}
