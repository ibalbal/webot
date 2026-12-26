package api

import "net/http"

// Credential discovery must not open a WebSocket, replace a device's connection
// epoch, dispatch work or affect another Agent using the same saved identity.
func (s *Server) aiCurrentDevice(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		jsonError(w, "native device query parameters are not allowed", 400)
		return
	}
	_, device := s.aiNativeDevice(w, r)
	if device == "" {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	aiJSON(w, map[string]any{"device": map[string]string{"id": device}})
}
