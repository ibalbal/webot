package api

import (
	"net/http"

	"github.com/openilink/openilink-hub/internal/auth"
)

func (s *Server) aiDeletePairing(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if err := svc.DeletePairing(auth.UserIDFromContext(r.Context()), r.PathValue("id")); err != nil {
		aiError(w, err)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiUpdateDevice(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var body struct {
		Name             string `json:"name"`
		DefaultEngine    string `json:"default_engine"`
		DefaultWorkspace string `json:"default_workspace"`
	}
	if !aiDecode(w, r, &body) {
		return
	}
	device, err := svc.UpdateDevice(auth.UserIDFromContext(r.Context()), r.PathValue("id"), body.Name, body.DefaultEngine, body.DefaultWorkspace)
	if err != nil {
		aiError(w, err)
		return
	}
	aiJSON(w, map[string]any{"device": device})
}
