package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/auth"
	"github.com/openilink/openilink-hub/internal/store"
)

type aiRate struct {
	at time.Time
	n  int
}

func (s *Server) aiControl() (*aicontrol.Service, error) {
	s.aiControlOnce.Do(func() { s.aiControlService, s.aiControlError = aicontrol.New(s.Store, s.aiNotify) })
	return s.aiControlService, s.aiControlError
}

func (s *Server) SetupAIControl() error {
	svc, e := s.aiControl()
	if e == nil && s.BotManager != nil {
		s.BotManager.SetAIControlHandler(svc)
	}
	return e
}

func (s *Server) RunAIControlWorker(ctx context.Context) {
	svc, e := s.aiControl()
	if e == nil {
		go s.runAIArtifactGC(ctx, svc)
		svc.Run(ctx)
	}
}

func (s *Server) aiNotify(ctx context.Context, n aicontrol.Notification) (string, string, error) {
	repo, ok := s.Store.(store.SendJobStore)
	if !ok {
		return "", "", errors.New("durable send unavailable")
	}
	if n.JobID != "" {
		job, e := repo.GetSendJob(n.JobID)
		if e != nil {
			return "", "", e
		}
		if job.BotID != n.BotID {
			return "", "", aicontrol.ErrDenied
		}
		return job.Status, job.ID, nil
	}
	b, e := s.Store.GetBot(n.BotID)
	if e != nil || b == nil || !b.AIControlEnabled {
		return "failed", "", nil
	}
	req := sendRequest{To: n.SenderID, Type: "text", Content: n.Text, TraceID: n.TraceID}
	if n.ArtifactID != "" {
		svc, err := s.aiControl()
		if err != nil {
			return "", "", err
		}
		a, err := svc.NotificationArtifact(n)
		if err != nil {
			return "failed", "", nil
		}
		data, err := s.readAIArtifact(a)
		if err != nil {
			return "failed", "", nil
		}
		req.Type, req.FileName, req.Content, req.Base64 = a.Kind, a.Name, "", base64.StdEncoding.EncodeToString(data)
	}
	return s.enqueueBotSendJob(ctx, n.BotID, n.ID, req)
}

func (s *Server) registerAIControlRoutes(mux, protected *http.ServeMux) {
	protected.HandleFunc("GET /api/ai-control/overview", s.aiOverview)
	protected.HandleFunc("POST /api/ai-control/connect-token", s.aiCreateConnectToken)
	protected.HandleFunc("POST /api/ai-control/pairings", s.aiCreatePairing)
	protected.HandleFunc("GET /api/ai-control/pairings", s.aiListPairings)
	protected.HandleFunc("DELETE /api/ai-control/pairings/{id}", s.aiDeletePairing)
	protected.HandleFunc("POST /api/ai-control/pairings/{id}/approve", s.aiApprovePairing)
	protected.HandleFunc("GET /api/ai-control/devices", s.aiListDevices)
	protected.HandleFunc("PATCH /api/ai-control/devices/{id}", s.aiUpdateDevice)
	protected.HandleFunc("DELETE /api/ai-control/devices/{id}", s.aiRevokeDevice)
	protected.HandleFunc("DELETE /api/ai-control/devices/{id}/record", s.aiDeleteDevice)
	protected.HandleFunc("GET /api/ai-control/grants", s.aiListGrants)
	protected.HandleFunc("PUT /api/ai-control/grants", s.aiPutGrant)
	protected.HandleFunc("DELETE /api/ai-control/grants/{id}", s.aiDeleteGrant)
	protected.HandleFunc("GET /api/ai-control/tasks", s.aiListTasks)
	protected.HandleFunc("GET /api/ai-control/tasks/{id}", s.aiGetTask)
	protected.HandleFunc("DELETE /api/ai-control/tasks/{id}", s.aiDeleteTask)
	protected.HandleFunc("POST /api/ai-control/tasks/{id}/cancel", s.aiCancelTask)
	protected.HandleFunc("POST /api/ai-control/approvals/{id}/resolve", s.aiResolveApproval)
	// /agent/v1/* wire protocol (100% compatible with webot-agent)
	mux.HandleFunc("POST /agent/v1/pairings/claim", s.aiClaim)
	mux.HandleFunc("POST /agent/v1/pairings/complete", s.aiComplete)
	mux.HandleFunc("GET /agent/v1/connect", s.aiConnect)
	mux.HandleFunc("GET /agent/v1/device", s.aiCurrentDevice)
	mux.HandleFunc("GET /agent/v1/tasks/{task}/attachments/{id}", s.aiDownloadAttachment)
	mux.HandleFunc("PUT /agent/v1/tasks/{task}/artifacts/{id}", s.aiUploadArtifact)
}

func aiJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func aiDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 32769))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		jsonError(w, "invalid AI control request", 400)
		return false
	}
	return true
}

func aiError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, aicontrol.ErrDenied):
		jsonError(w, "not found or not authorized", 404)
	case errors.Is(e, aicontrol.ErrExpired):
		jsonError(w, "pairing expired or already consumed", 410)
	case errors.Is(e, aicontrol.ErrConflict):
		jsonError(w, "operation conflicts with current state", 409)
	case errors.Is(e, aicontrol.ErrCapacity):
		jsonError(w, "AI control capacity reached", 429)
	default:
		jsonError(w, "AI control temporarily unavailable", 503)
	}
}

func (s *Server) aiService(w http.ResponseWriter) *aicontrol.Service {
	svc, e := s.aiControl()
	if e != nil {
		aiError(w, e)
		return nil
	}
	return svc
}

func (s *Server) aiOverview(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	userID := auth.UserIDFromContext(r.Context())
	botID := r.URL.Query().Get("bot_id")
	bots, err := s.Store.ListBotsByUser(userID)
	if err != nil {
		jsonError(w, "failed to load bots", 500)
		return
	}
	overview, err := svc.Overview(userID, botID)
	if err != nil {
		aiError(w, err)
		return
	}
	type botItem struct {
		ID               string `json:"id"`
		Name             string `json:"name"`
		DisplayName      string `json:"display_name"`
		Status           string `json:"status"`
		AIControlEnabled bool   `json:"ai_control_enabled"`
	}
	botList := make([]botItem, 0, len(bots))
	for _, b := range bots {
		status := b.Status
		if s.BotManager != nil {
			if inst, ok := s.BotManager.GetInstance(b.ID); ok {
				status = inst.Status()
			}
		}
		botList = append(botList, botItem{
			ID:               b.ID,
			Name:             b.Name,
			DisplayName:      b.DisplayName,
			Status:           status,
			AIControlEnabled: b.AIControlEnabled,
		})
	}
	aiJSON(w, map[string]any{
		"bots":               botList,
		"devices":            overview.Devices,
		"grants":             overview.Grants,
		"sessions":           overview.Sessions,
		"tasks":              overview.Tasks,
		"pairings":           overview.Pairings,
		"connections":        overview.Pairings,
		"online_connections": overview.Connections,
	})
}

func (s *Server) aiCreateConnectToken(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var body struct {
		BotID string `json:"bot_id"`
	}
	if !aiDecode(w, r, &body) {
		return
	}
	p, code, err := svc.CreateConnectionPairing(auth.UserIDFromContext(r.Context()), body.BotID)
	if err != nil {
		aiError(w, err)
		return
	}
	origin := ""
	if s.Config != nil && s.Config.RPOrigin != "" {
		origin = strings.TrimRight(s.Config.RPOrigin, "/")
	}
	if origin == "" && r.Host != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	transport := "tls"
	if u, parseErr := url.Parse(origin); parseErr == nil && strings.EqualFold(u.Scheme, "http") {
		transport = "private-http"
	}
	payload, _ := json.Marshal(struct {
		V         int    `json:"v"`
		Server    string `json:"server"`
		Code      string `json:"code"`
		ExpiresAt int64  `json:"expires_at"`
		Transport string `json:"transport"`
	}{
		V:         1,
		Server:    origin,
		Code:      code,
		ExpiresAt: p.ExpiresAt,
		Transport: transport,
	})
	token := "wb1." + base64.RawURLEncoding.EncodeToString(payload)
	command := "webot-agent connect --token '" + token + "'"
	aiJSON(w, map[string]any{
		"pairing":       p,
		"code":          code,
		"token":         token,
		"command":       command,
		"transport":     transport,
		"connection_id": p.ID,
		"expires_at":    p.ExpiresAt,
	})
}

func (s *Server) aiCreatePairing(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var body struct {
		BotID           string `json:"bot_id"`
		ConnectionToken bool   `json:"connection_token"`
	}
	if !aiDecode(w, r, &body) {
		return
	}
	var p aicontrol.Pairing
	var code string
	var e error
	if body.ConnectionToken {
		p, code, e = svc.CreateConnectionPairing(auth.UserIDFromContext(r.Context()), body.BotID)
	} else {
		p, code, e = svc.CreatePairing(auth.UserIDFromContext(r.Context()), body.BotID)
	}
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"pairing": p, "code": code})
}

func (s *Server) aiListPairings(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	v, e := svc.Pairings(auth.UserIDFromContext(r.Context()), r.URL.Query().Get("bot_id"))
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"pairings": v})
}

func (s *Server) aiApprovePairing(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if e := svc.ApprovePairing(auth.UserIDFromContext(r.Context()), r.PathValue("id")); e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiListDevices(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	v, e := svc.Devices(auth.UserIDFromContext(r.Context()), r.URL.Query().Get("bot_id"))
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"devices": v})
}

func (s *Server) aiRevokeDevice(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if e := svc.Revoke(auth.UserIDFromContext(r.Context()), r.PathValue("id")); e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiDeleteDevice(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if err := svc.DeleteDevice(auth.UserIDFromContext(r.Context()), r.PathValue("id")); err != nil {
		aiError(w, err)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiListGrants(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	v, e := svc.Grants(auth.UserIDFromContext(r.Context()), r.URL.Query().Get("bot_id"))
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"grants": v})
}

func (s *Server) aiPutGrant(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var body struct {
		BotID     string `json:"bot_id"`
		SenderID  string `json:"sender_id"`
		DeviceID  string `json:"device_id"`
		Workspace string `json:"workspace"`
		Policy    string `json:"policy"`
	}
	if !aiDecode(w, r, &body) {
		return
	}
	v, e := svc.PutGrant(auth.UserIDFromContext(r.Context()), aicontrol.Grant{
		BotID:     body.BotID,
		SenderID:  body.SenderID,
		DeviceID:  body.DeviceID,
		Workspace: body.Workspace,
		Policy:    body.Policy,
	})
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"grant": v})
}

func (s *Server) aiDeleteGrant(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if e := svc.DeleteGrant(auth.UserIDFromContext(r.Context()), r.PathValue("id")); e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiListTasks(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	v, e := svc.Tasks(auth.UserIDFromContext(r.Context()), r.URL.Query().Get("bot_id"))
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"tasks": v})
}

func (s *Server) aiGetTask(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	v, a, e := svc.Task(auth.UserIDFromContext(r.Context()), r.PathValue("id"))
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"task": v, "approvals": a})
}

func (s *Server) aiCancelTask(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if e := svc.Cancel(auth.UserIDFromContext(r.Context()), r.PathValue("id")); e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiDeleteTask(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if e := svc.DeleteTask(auth.UserIDFromContext(r.Context()), r.PathValue("id")); e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiResolveApproval(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var body struct {
		Allow *bool `json:"allow"`
	}
	if !aiDecode(w, r, &body) {
		return
	}
	if body.Allow == nil {
		jsonError(w, "allow is required", 400)
		return
	}
	if e := svc.Resolve(auth.UserIDFromContext(r.Context()), r.PathValue("id"), *body.Allow); e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]bool{"ok": true})
}

func (s *Server) aiPublicAllowed(w http.ResponseWriter, r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	key := host + ":" + r.URL.Path
	s.aiRateMu.Lock()
	defer s.aiRateMu.Unlock()
	if s.aiRates == nil {
		s.aiRates = map[string]aiRate{}
	}
	now := time.Now()
	if len(s.aiRates) > 2048 {
		for k, v := range s.aiRates {
			if now.Sub(v.at) > time.Minute {
				delete(s.aiRates, k)
			}
		}
		if len(s.aiRates) > 2048 {
			jsonError(w, "too many pairing requests", 429)
			return false
		}
	}
	v := s.aiRates[key]
	if now.Sub(v.at) >= time.Minute {
		v = aiRate{at: now}
	}
	v.n++
	s.aiRates[key] = v
	limit := 15
	if strings.HasSuffix(r.URL.Path, "complete") {
		limit = 90
	}
	if v.n > limit {
		w.Header().Set("Retry-After", "60")
		jsonError(w, "too many pairing requests", 429)
		return false
	}
	return true
}

func (s *Server) aiClaim(w http.ResponseWriter, r *http.Request) {
	if !s.aiPublicAllowed(w, r) {
		return
	}
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var b struct {
		Code        string `json:"code"`
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	if !aiDecode(w, r, &b) {
		return
	}
	id, t, expires, e := svc.Claim(b.Code, b.Name, b.Fingerprint)
	if e != nil {
		aiError(w, e)
		return
	}
	aiJSON(w, map[string]any{"pairing_id": id, "claim_token": t, "expires_at": expires})
}

func (s *Server) aiComplete(w http.ResponseWriter, r *http.Request) {
	if !s.aiPublicAllowed(w, r) {
		return
	}
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	var b struct {
		PairingID  string `json:"pairing_id"`
		ClaimToken string `json:"claim_token"`
	}
	if !aiDecode(w, r, &b) {
		return
	}
	d, t, p, e := svc.Complete(b.PairingID, b.ClaimToken)
	if e != nil {
		aiError(w, e)
		return
	}
	if p {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(202)
		aiJSON(w, map[string]string{"status": "pending"})
		return
	}
	aiJSON(w, map[string]string{"device_id": d, "device_token": t})
}

func (s *Server) aiConnect(w http.ResponseWriter, r *http.Request) {
	svc := s.aiService(w)
	if svc == nil {
		return
	}
	if r.Header.Get("Origin") != "" || r.URL.RawQuery != "" {
		jsonError(w, "native Agent connection required", 403)
		return
	}
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		jsonError(w, "device credential required", 401)
		return
	}
	d, e := svc.Authenticate(strings.TrimPrefix(header, "Bearer "))
	if e != nil {
		jsonError(w, "device credential invalid or revoked", 401)
		return
	}
	ws, e := (&websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }}).Upgrade(w, r, nil)
	if e != nil {
		return
	}
	done := make(chan struct{})
	var once sync.Once
	closeFn := func() { once.Do(func() { close(done); _ = ws.Close() }) }
	defer closeFn()
	send := make(chan aicontrol.Envelope, 64)
	push := func(e aicontrol.Envelope) bool {
		select {
		case <-done:
			return false
		default:
		}
		select {
		case send <- e:
			return true
		default:
			closeFn()
			return false
		}
	}
	welcome, e := svc.Attach(d.ID, push, closeFn)
	if e != nil {
		return
	}
	defer svc.Detach(d.ID, welcome.Epoch)
	send <- welcome
	go func() {
		defer closeFn()
		for {
			select {
			case <-done:
				return
			case f := <-send:
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if ws.WriteJSON(f) != nil {
					return
				}
			}
		}
	}()
	ws.SetReadLimit(64 << 10)
	for {
		_ = ws.SetReadDeadline(time.Now().Add(60 * time.Second))
		var f aicontrol.Envelope
		if ws.ReadJSON(&f) != nil {
			return
		}
		if e := svc.Receive(d.ID, welcome.Epoch, f); e != nil {
			data, _ := json.Marshal(map[string]any{"error": "invalid or unauthorized Agent event", "auth_revoked": errors.Is(e, aicontrol.ErrDenied)})
			push(aicontrol.Envelope{V: 1, Type: "protocol.error", EventID: generateTraceID(), DeviceID: d.ID, Epoch: welcome.Epoch, Data: data})
			_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "Agent authorization or protocol rejected"), time.Now().Add(time.Second))
			return
		}
		if f.Type != "heartbeat" && f.Type != "event.ack" {
			data, _ := json.Marshal(map[string]string{"event_id": f.EventID})
			push(aicontrol.Envelope{V: 1, Type: "event.ack", EventID: generateTraceID(), DeviceID: d.ID, Epoch: welcome.Epoch, Data: data})
		}
		if f.Type == "heartbeat" {
			push(aicontrol.Envelope{V: 1, Type: "heartbeat", EventID: generateTraceID(), DeviceID: d.ID, Epoch: welcome.Epoch, Data: json.RawMessage(`{}`)})
		}
		if f.Type == "device.hello" {
			svc.Sync(d.ID)
		}
	}
}
