package aicontrol

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openilink/openilink-hub/internal/store"
)

var ErrDenied = errors.New("not found or not authorized")
var ErrConflict = errors.New("operation conflicts with current state")
var ErrExpired = errors.New("pairing expired or already consumed")
var ErrCapacity = errors.New("AI control capacity reached")

type Notifier func(context.Context, Notification) (status, jobID string, err error)

type peer struct {
	epoch string
	send  func(Envelope) bool
	close func()
}

type Service struct {
	mu     sync.Mutex
	store  store.Store
	repo   store.AIControlStore
	peers  map[string]peer
	notify Notifier
	now    func() time.Time
}

func New(s store.Store, notify Notifier) (*Service, error) {
	r, ok := s.(store.AIControlStore)
	if !ok {
		return nil, errors.New("AI control durable store unavailable")
	}
	svc := &Service{store: s, repo: r, peers: map[string]peer{}, notify: notify, now: time.Now}
	if err := svc.change(func(st *State) error {
		for _, d := range st.Devices {
			if d.Status != "revoked" {
				d.Status = "offline"
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return svc, nil
}

func id(prefix string) string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic("secure random unavailable")
	}
	return prefix + hex.EncodeToString(b)
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func bounded(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func policy(s string) bool { return s == "read-only" || s == "workspace-write" }

func (s *Service) load() (*State, int64, error) {
	v, b, e := s.repo.LoadAIControlState()
	if e != nil {
		return nil, 0, e
	}
	st := newState()
	if len(b) > 0 {
		if len(b) > MaxState {
			return nil, 0, ErrCapacity
		}
		if e = json.Unmarshal(b, st); e != nil {
			return nil, 0, errors.New("invalid AI control state")
		}
	}
	return st, v, nil
}

// change serializes local operations and commits the entire typed state by SQL CAS.
// Functions passed here must never produce network or other external side effects.
func (s *Service) change(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempt := 0; attempt < 4; attempt++ {
		st, v, e := s.load()
		if e != nil {
			return e
		}
		before, _ := json.Marshal(st)
		s.cleanup(st)
		if e = fn(st); e != nil {
			return e
		}
		b, e := json.Marshal(st)
		if e != nil {
			return e
		}
		if len(b) > MaxState {
			return ErrCapacity
		}
		if v > 0 && bytes.Equal(before, b) {
			return nil
		}
		ok, e := s.repo.SaveAIControlState(v, b)
		if e != nil {
			return e
		}
		if ok {
			return nil
		}
	}
	return ErrConflict
}

func (s *Service) read(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, _, e := s.load()
	if e != nil {
		return e
	}
	return fn(st)
}

func (s *Service) cleanup(st *State) {
	now := s.now().Unix()
	cut := now - 7*86400
	for k, t := range st.Tasks {
		if terminal(t.Status) && t.UpdatedAt < cut {
			delete(st.Tasks, k)
			for a, v := range st.Approvals {
				if v.TaskID == k {
					delete(st.Approvals, a)
				}
			}
		}
	}
	for k, v := range st.Notifications {
		if v.CreatedAt < cut && v.Status != "pending" {
			delete(st.Notifications, k)
		}
	}
	for k, v := range st.Inbox {
		if v.At < cut {
			delete(st.Inbox, k)
		}
	}
	for k, v := range st.Events {
		if v.At < cut {
			delete(st.Events, k)
		}
	}
	for k, p := range st.Pairings {
		if p.ExpiresAt < cut {
			delete(st.Pairings, k)
			delete(st.CodeHashes, k)
			delete(st.ClaimHashes, k)
		}
	}
	for device, d := range st.Devices {
		if d.DeletedAt == 0 || d.DeletedAt >= cut {
			continue
		}
		inflight := false
		for _, task := range st.Tasks {
			if task.DeviceID == device && !terminal(task.Status) {
				inflight = true
				break
			}
		}
		if inflight {
			continue
		}
		delete(st.Devices, device)
		delete(st.TokenHashes, device)
		delete(st.DeviceSeq, device)
		for key := range st.Events {
			if strings.HasPrefix(key, device+":") {
				delete(st.Events, key)
			}
		}
	}
	active := map[string]bool{}
	for _, t := range st.Tasks {
		active[t.SessionID] = true
	}
	for _, sid := range st.Selections {
		active[sid] = true
	}
	for _, mode := range st.ChatModes {
		if mode != nil {
			active[mode.SessionID] = true
		}
	}
	for k := range st.Sessions {
		if !active[k] {
			delete(st.Sessions, k)
		}
	}
}

func (s *Service) authorizedBot(owner, botID string) (*store.Bot, error) {
	if botID == "" {
		return nil, ErrDenied
	}
	b, e := s.store.GetBot(botID)
	if e != nil || b == nil || b.UserID != owner || !b.AIControlEnabled {
		return nil, ErrDenied
	}
	return b, nil
}

func (s *Service) deviceValid(d *Device) bool {
	if d == nil || d.Status == "revoked" || d.DeletedAt != 0 {
		return false
	}
	_, e := s.authorizedBot(d.OwnerID, d.BotID)
	return e == nil
}

func (s *Service) CreatePairing(owner, botID string) (Pairing, string, error) {
	return s.createPairing(owner, botID, false)
}

// CreateConnectionPairing grants the bearer of a short-lived, one-use code
// permission to bind a device. Only the bot owner may mint this code;
// the public claim endpoint never accepts a client-selected approval policy.
func (s *Service) CreateConnectionPairing(owner, botID string) (Pairing, string, error) {
	return s.createPairing(owner, botID, true)
}

func (s *Service) createPairing(owner, botID string, connectionToken bool) (Pairing, string, error) {
	if _, e := s.authorizedBot(owner, botID); e != nil {
		return Pairing{}, "", e
	}
	code := strings.ToUpper(id("")[:16])
	p := Pairing{ID: id("pair_"), OwnerID: owner, BotID: botID, Status: "pending", ExpiresAt: s.now().Unix() + 300, ConnectionToken: connectionToken}
	e := s.change(func(st *State) error {
		if len(st.Pairings) >= 100 {
			return ErrCapacity
		}
		st.Pairings[p.ID] = &p
		st.CodeHashes[p.ID] = hash(code)
		return nil
	})
	return p, code, e
}

func (s *Service) Pairings(owner, botID string) ([]Pairing, error) {
	if _, e := s.authorizedBot(owner, botID); e != nil {
		return nil, e
	}
	out := []Pairing{}
	e := s.read(func(st *State) error {
		for _, p := range st.Pairings {
			if p.OwnerID == owner && p.BotID == botID {
				v := *p
				if v.ExpiresAt < s.now().Unix() && v.Status != "completed" {
					v.Status = "expired"
				}
				out = append(out, v)
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ExpiresAt > out[j].ExpiresAt })
	return out, e
}

func (s *Service) Claim(code, name, fingerprint string) (pairID, token string, expiry int64, err error) {
	if len(code) != 16 || strings.TrimSpace(name) == "" || len(name) > 80 || len(fingerprint) != 32 {
		return "", "", 0, ErrDenied
	}
	if _, e := hex.DecodeString(fingerprint); e != nil {
		return "", "", 0, ErrDenied
	}
	token = id("claim_")
	err = s.change(func(st *State) error {
		for k, p := range st.Pairings {
			if st.CodeHashes[k] == hash(strings.ToUpper(code)) && p.Status == "pending" && p.ExpiresAt > s.now().Unix() {
				if _, e := s.authorizedBot(p.OwnerID, p.BotID); e != nil {
					return e
				}
				p.Status = "claimed"
				if p.ConnectionToken {
					p.Status = "approved"
				}
				p.Name = name
				p.Fingerprint = fingerprint
				st.ClaimHashes[k] = hash(token)
				delete(st.CodeHashes, k)
				pairID = k
				expiry = p.ExpiresAt
				return nil
			}
		}
		return ErrExpired
	})
	return
}

func (s *Service) ApprovePairing(owner, pairID string) error {
	return s.change(func(st *State) error {
		p := st.Pairings[pairID]
		if p == nil || p.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, p.BotID); e != nil {
			return e
		}
		if p.Status != "claimed" || p.ExpiresAt <= s.now().Unix() {
			return ErrExpired
		}
		p.Status = "approved"
		return nil
	})
}

func (s *Service) Complete(pairID, claim string) (device, token string, pending bool, err error) {
	token = id("device_")
	err = s.change(func(st *State) error {
		p := st.Pairings[pairID]
		if p == nil || len(claim) > 128 || st.ClaimHashes[pairID] != hash(claim) || p.ExpiresAt <= s.now().Unix() {
			return ErrExpired
		}
		if _, e := s.authorizedBot(p.OwnerID, p.BotID); e != nil {
			return e
		}
		if p.Status == "claimed" {
			pending = true
			return nil
		}
		if p.Status != "approved" {
			return ErrExpired
		}
		activeDevices := 0
		for _, d := range st.Devices {
			if d.DeletedAt == 0 {
				activeDevices++
			}
		}
		if activeDevices >= 32 || len(st.Devices) >= maxDeviceRecords {
			return ErrCapacity
		}
		device = id("dev_")
		d := &Device{ID: device, OwnerID: p.OwnerID, BotID: p.BotID, Name: p.Name, Status: "offline", Capabilities: map[string]Capability{}, Workspaces: []Workspace{}}
		st.Devices[device] = d
		st.TokenHashes[device] = hash(token)
		p.DeviceID = device
		p.Status = "completed"
		delete(st.ClaimHashes, pairID)
		return nil
	})
	if pending {
		token = ""
	}
	return
}

func (s *Service) Authenticate(token string) (Device, error) {
	var out Device
	e := s.read(func(st *State) error {
		if len(token) < 20 || len(token) > 128 {
			return ErrDenied
		}
		h := hash(token)
		for k, v := range st.TokenHashes {
			if v == h {
				d := st.Devices[k]
				if !s.deviceValid(d) {
					return ErrDenied
				}
				out = *d
				return nil
			}
		}
		return ErrDenied
	})
	return out, e
}

func (s *Service) Devices(owner, botID string) ([]Device, error) {
	b, e := s.authorizedBot(owner, botID)
	if e != nil {
		return nil, e
	}
	out := []Device{}
	e = s.change(func(st *State) error {
		if err := s.ensureOwnerGrants(st, b); err != nil {
			return err
		}
		for _, d := range st.Devices {
			if d.OwnerID == owner && d.BotID == botID && d.DeletedAt == 0 {
				v := *d
				if v.Status == "online" && v.LastSeen < s.now().Unix()-60 {
					v.Status = "offline"
				}
				out = append(out, v)
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, e
}

func (s *Service) Revoke(owner, device string) error {
	e := s.change(func(st *State) error {
		d := st.Devices[device]
		if d == nil || d.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, d.BotID); e != nil {
			return e
		}
		d.Status = "revoked"
		delete(st.TokenHashes, device)
		for _, t := range st.Tasks {
			if t.DeviceID == device && !terminal(t.Status) {
				s.cancel(st, t)
			}
		}
		return nil
	})
	if e == nil {
		s.mu.Lock()
		p, ok := s.peers[device]
		delete(s.peers, device)
		s.mu.Unlock()
		if ok {
			p.close()
		}
	}
	return e
}

func (s *Service) Grants(owner, botID string) ([]Grant, error) {
	b, e := s.authorizedBot(owner, botID)
	if e != nil {
		return nil, e
	}
	out := []Grant{}
	e = s.change(func(st *State) error {
		if err := s.ensureOwnerGrants(st, b); err != nil {
			return err
		}
		for _, g := range st.Grants {
			if g.OwnerID == owner && g.BotID == botID {
				out = append(out, *g)
			}
		}
		return nil
	})
	return out, e
}

func (s *Service) PutGrant(owner string, g Grant) (Grant, error) {
	if _, e := s.authorizedBot(owner, g.BotID); e != nil {
		return Grant{}, e
	}
	if strings.TrimSpace(g.SenderID) == "" || len(g.SenderID) > 256 || !policy(g.Policy) {
		return Grant{}, ErrConflict
	}
	g.OwnerID = owner
	g.ID = id("grant_")
	e := s.change(func(st *State) error {
		d := st.Devices[g.DeviceID]
		if d == nil || d.OwnerID != owner || d.BotID != g.BotID || !s.deviceValid(d) {
			return ErrDenied
		}
		valid := false
		for _, w := range d.Workspaces {
			if w.Alias == g.Workspace && !(g.Policy == "workspace-write" && w.Policy == "read-only") {
				valid = true
			}
		}
		if !valid {
			return ErrConflict
		}
		for k, v := range st.Grants {
			if v.BotID == g.BotID && v.SenderID == g.SenderID && v.DeviceID == g.DeviceID && v.Workspace == g.Workspace {
				if v.OwnerDefault {
					return ErrConflict
				}
				g.ID = k
			}
		}
		manual := 0
		for _, v := range st.Grants {
			if !v.OwnerDefault {
				manual++
			}
		}
		if manual >= 256 && st.Grants[g.ID] == nil {
			return ErrCapacity
		}
		cp := g
		st.Grants[g.ID] = &cp
		return nil
	})
	return g, e
}

func (s *Service) DeleteGrant(owner, gid string) error {
	return s.change(func(st *State) error {
		g := st.Grants[gid]
		if g == nil || g.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, g.BotID); e != nil {
			return e
		}
		if g.OwnerDefault {
			return ErrConflict
		}
		delete(st.Grants, gid)
		for _, t := range st.Tasks {
			if t.BotID == g.BotID && t.SenderID == g.SenderID && t.DeviceID == g.DeviceID && t.Workspace == g.Workspace && !terminal(t.Status) {
				s.cancel(st, t)
			}
		}
		return nil
	})
}

func (s *Service) Tasks(owner, botID string) ([]Task, error) {
	if _, e := s.authorizedBot(owner, botID); e != nil {
		return nil, e
	}
	out := []Task{}
	e := s.read(func(st *State) error {
		for _, t := range st.Tasks {
			if t.OwnerID == owner && t.BotID == botID {
				out = append(out, *t)
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	if len(out) > 100 {
		out = out[:100]
	}
	return out, e
}

func (s *Service) Task(owner, tid string) (Task, []Approval, error) {
	var t Task
	out := []Approval{}
	e := s.read(func(st *State) error {
		x := st.Tasks[tid]
		if x == nil || x.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, x.BotID); e != nil {
			return e
		}
		t = *x
		for _, a := range st.Approvals {
			if a.TaskID == tid {
				out = append(out, *a)
			}
		}
		return nil
	})
	return t, out, e
}

func (s *Service) Cancel(owner, tid string) error {
	return s.change(func(st *State) error {
		t := st.Tasks[tid]
		if t == nil || t.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, t.BotID); e != nil {
			return e
		}
		s.cancel(st, t)
		return nil
	})
}

func (s *Service) cancel(st *State, t *Task) {
	if terminal(t.Status) {
		return
	}
	if t.Status == "queued" {
		t.Status = "canceled"
		s.finish(st, t)
	} else {
		t.Status = "cancel_requested"
	}
	t.UpdatedAt = s.now().Unix()
}

func (s *Service) Resolve(owner, aid string, allow bool) error {
	return s.change(func(st *State) error {
		a := st.Approvals[aid]
		if a == nil {
			return ErrDenied
		}
		t := st.Tasks[a.TaskID]
		if t == nil || t.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, t.BotID); e != nil {
			return e
		}
		return s.resolve(st, a, t, allow)
	})
}

func (s *Service) resolve(st *State, a *Approval, t *Task, allow bool) error {
	if a.Status != "pending" || a.ExpiresAt <= s.now().Unix() || terminal(t.Status) || t.Status == "cancel_requested" {
		return ErrConflict
	}
	a.Status = "resolved"
	a.Allow = allow
	t.Status = "running"
	t.UpdatedAt = s.now().Unix()
	return nil
}

// Overview returns devices, grants, sessions, tasks, pairings, and live connection count
// for the given owner, optionally filtered to a single botID.
func (s *Service) Overview(owner, botID string) (Overview, error) {
	out := Overview{
		Devices:  []Device{},
		Grants:   []Grant{},
		Sessions: []Session{},
		Tasks:    []Task{},
		Pairings: []Pairing{},
	}
	bots, err := s.store.ListBotsByUser(owner)
	if err != nil {
		return out, err
	}
	allowedBots := map[string]*store.Bot{}
	for i := range bots {
		b := &bots[i]
		if botID != "" && b.ID != botID {
			continue
		}
		allowedBots[b.ID] = b
	}
	if botID != "" && allowedBots[botID] == nil {
		return out, ErrDenied
	}

	now := s.now().Unix()
	err = s.change(func(st *State) error {
		for _, b := range allowedBots {
			if b.AIControlEnabled {
				if e := s.ensureOwnerGrants(st, b); e != nil {
					return e
				}
			}
		}
		for _, d := range st.Devices {
			if d.OwnerID == owner && allowedBots[d.BotID] != nil && d.DeletedAt == 0 {
				v := *d
				if v.Status == "online" && v.LastSeen < now-60 {
					v.Status = "offline"
				}
				if v.Status == "online" {
					out.Connections++
				}
				out.Devices = append(out.Devices, v)
			}
		}
		for _, g := range st.Grants {
			if g.OwnerID == owner && allowedBots[g.BotID] != nil {
				out.Grants = append(out.Grants, *g)
			}
		}
		for _, ses := range st.Sessions {
			if ses.OwnerID == owner && allowedBots[ses.BotID] != nil {
				out.Sessions = append(out.Sessions, *ses)
			}
		}
		for _, t := range st.Tasks {
			if t.OwnerID == owner && allowedBots[t.BotID] != nil {
				out.Tasks = append(out.Tasks, *t)
			}
		}
		for _, p := range st.Pairings {
			if p.OwnerID == owner && allowedBots[p.BotID] != nil {
				v := *p
				if v.ExpiresAt < now && v.Status != "completed" {
					v.Status = "expired"
				}
				out.Pairings = append(out.Pairings, v)
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	sort.Slice(out.Devices, func(i, j int) bool { return out.Devices[i].Name < out.Devices[j].Name })
	sort.Slice(out.Sessions, func(i, j int) bool { return out.Sessions[i].Ordinal > out.Sessions[j].Ordinal })
	sort.Slice(out.Tasks, func(i, j int) bool { return out.Tasks[i].CreatedAt > out.Tasks[j].CreatedAt })
	if len(out.Tasks) > 100 {
		out.Tasks = out.Tasks[:100]
	}
	sort.Slice(out.Pairings, func(i, j int) bool { return out.Pairings[i].ExpiresAt > out.Pairings[j].ExpiresAt })
	return out, nil
}

func selectionKey(botID, sender string) string { return botID + ":" + sender }

func (s *Service) grant(st *State, t *Task) bool {
	for _, g := range st.Grants {
		if g.OwnerID == t.OwnerID && g.BotID == t.BotID && g.SenderID == t.SenderID && g.DeviceID == t.DeviceID && g.Workspace == t.Workspace && !(t.Policy == "workspace-write" && g.Policy == "read-only") {
			return true
		}
	}
	return false
}

func (s *Service) notification(st *State, nid, botID, sender, tid, text, trace string) {
	if len(st.Notifications) > 1000 {
		var oldest string
		var at int64
		for k, v := range st.Notifications {
			if v.Status != "pending" && v.Status != "queued" && v.Status != "preparing" && v.Status != "sending" && (oldest == "" || v.CreatedAt < at) {
				oldest = k
				at = v.CreatedAt
			}
		}
		if oldest != "" {
			delete(st.Notifications, oldest)
		}
	}
	if st.Notifications[nid] != nil {
		return
	}
	st.Notifications[nid] = &Notification{ID: nid, BotID: botID, SenderID: sender, TaskID: tid, Text: bounded(text, 10000), TraceID: trace, Status: "pending", CreatedAt: s.now().Unix()}
}

func (s *Service) finish(st *State, t *Task) {
	t.UpdatedAt = s.now().Unix()
	text := fmt.Sprintf("任务 %s：%s", t.ID, t.Status)
	if t.Output != "" {
		text += "\n" + bounded(t.Output, 9000)
	}
	if t.Error != "" {
		text += "\n" + t.Error
	}
	text = bounded(text, 10000)
	// A late definitive result may reconcile an earlier unknown receipt. Each
	// changed terminal notification needs a new immutable idempotency key; an
	// identical repeat keeps its existing receipt instead of resetting to pending.
	if t.NotificationID == "" && st.Notifications["ai:"+t.ID+":final:1"] != nil {
		t.NotificationID = "ai:" + t.ID + ":final:1"
		t.NotificationRevision = 1
	}
	if previous := st.Notifications[t.NotificationID]; previous != nil && previous.Text == text {
		t.NotificationStatus = previous.Status
		t.NotificationJobID = previous.JobID
		return
	}
	t.NotificationRevision++
	t.NotificationID = fmt.Sprintf("ai:%s:final:%d", t.ID, t.NotificationRevision)
	t.NotificationStatus = "pending"
	t.NotificationJobID = ""
	s.notification(st, t.NotificationID, t.BotID, t.SenderID, t.ID, text, t.TraceID)
}

// HandleMessage processes an authorized private message directed to AI control on bot.
func (s *Service) HandleMessage(bot *store.Bot, sender, msgType, content, externalID string, sourceMsgDBID int64) error {
	if bot == nil || !bot.AIControlEnabled {
		return ErrDenied
	}
	if sender == "" || externalID == "" {
		return nil
	}
	if msgType == "" {
		msgType = "text"
	}
	if msgType != "text" && !mediaKind(msgType) {
		return nil
	}
	if _, e := s.authorizedBot(bot.UserID, bot.ID); e != nil {
		return e
	}
	key := selectionKey(bot.ID, sender)
	source := hash(bot.ID + ":" + externalID)
	fingerprint := hash(sender + ":" + content)
	traceID := id("tr_")
	return s.change(func(st *State) error {
		if err := s.ensureOwnerGrants(st, bot); err != nil {
			return err
		}
		// No generic subscription or unauthenticated contact may trigger even status replies.
		authorized := false
		for _, g := range st.Grants {
			if g.OwnerID == bot.UserID && g.BotID == bot.ID && g.SenderID == sender {
				authorized = true
			}
		}
		mode := st.ChatModes[key]
		inEnvironment := mode != nil && mode.BotID == bot.ID && mode.SenderID == sender
		if !authorized && !inEnvironment {
			return nil
		}
		// Reserve task completion space before admitting any new chat message,
		// including commands with notification payloads. Administrative cancellation
		// and revocation remain available independently of this ingress budget.
		current, _ := json.Marshal(st)
		active := 0
		for _, t := range st.Tasks {
			if !terminal(t.Status) {
				active++
			}
		}
		if len(current)+active*(768<<10)+(64<<10) > 12<<20 {
			return ErrCapacity
		}
		if prev, ok := st.Inbox[source]; ok {
			if prev.Fingerprint != fingerprint {
				return ErrConflict
			}
			return nil
		}
		if len(st.Inbox) > 5000 || len(st.Notifications) > 2000 {
			return ErrCapacity
		}
		st.Inbox[source] = Receipt{At: s.now().Unix(), Fingerprint: fingerprint}
		reply := func(text string) {
			s.notification(st, "ai:source:"+source, bot.ID, sender, "", text, traceID)
		}
		if !authorized {
			if isNaturalExit(content) {
				delete(st.ChatModes, key)
				reply("已退出电脑控制模式。")
				return nil
			}
			reply("当前电脑环境的授权已失效，请检查授权，或发送「退出电脑」退出。")
			return nil
		}
		if isNaturalExit(content) {
			if st.ChatModes[key] == nil {
				reply("当前没有进入电脑控制模式。")
			} else {
				delete(st.ChatModes, key)
				reply("已退出电脑控制模式，恢复普通助手对话。已开始的任务会继续运行。")
			}
			return nil
		}
		attachments, attachmentSources, attachmentErr := s.sourceAttachments(bot, sender, externalID, sourceMsgDBID)
		if attachmentErr != nil {
			if errors.Is(attachmentErr, ErrCapacity) {
				reply("附件超过限制：单文件20MiB，每条消息最多8个附件、共40MiB。")
			} else {
				reply("无法确认附件来源，请重新发送附件。")
			}
			return nil
		}
		if mediaKind(msgType) && len(attachments) == 0 {
			reply("无法读取这条消息的附件，请重新发送图片或文件。")
			return nil
		}
		if len(attachments) > 0 && strings.TrimSpace(content) == "" {
			content = "请查看本条消息的附件，并按当前对话要求处理。"
		}
		if len(attachments) == 0 && isNaturalListDevices(content) {
			return s.listDevicesReply(st, bot, sender, reply)
		}
		if len(attachments) == 0 {
			if target, prefEngine, prefWorkspace, ok := parseNaturalConnect(content); ok {
				device, errMsg := s.resolveConnectTarget(st, bot, sender, target)
				if errMsg != "" {
					reply(errMsg)
					return nil
				}
				if device == nil {
					return s.listDevicesReply(st, bot, sender, reply)
				}
				session, msg, err := s.enterDeviceSession(st, bot, sender, device, prefEngine, prefWorkspace)
				if err != nil {
					return err
				}
				if msg != "" {
					reply(msg)
					return nil
				}
				reply(fmt.Sprintf("已连接到 %s（%s / %s）。直接发消息即可操作电脑；说「退出电脑」可结束。", device.Name, session.Engine, session.Workspace))
				return nil
			}
		}
		parts := strings.Fields(content)
		if len(parts) == 0 {
			reply("发送：电脑 / 使用 <电脑> <codex|claude> <工作区> / 状态 / 新会话 / 停止 <任务号>")
			return nil
		}
		switch parts[0] {
		case "电脑":
			lines := []string{}
			for _, v := range st.Devices {
				if v.BotID == bot.ID && v.Status != "revoked" && v.DeletedAt == 0 {
					for _, g := range st.Grants {
						if g.DeviceID == v.ID && g.SenderID == sender {
							lines = append(lines, fmt.Sprintf("%s (%s) %s 工作区:%s", v.Name, v.ID, v.Status, g.Workspace))
						}
					}
				}
			}
			sort.Strings(lines)
			reply(strings.Join(lines, "\n"))
			return nil
		case "使用":
			if len(parts) != 4 {
				reply("用法：使用 <电脑名称或ID> <codex|claude> <工作区>")
				return nil
			}
			var device *Device
			for _, v := range st.Devices {
				if v.BotID == bot.ID && v.Status != "revoked" && v.DeletedAt == 0 && (v.ID == parts[1] || v.Name == parts[1]) {
					if device != nil {
						reply("电脑名称重复，请使用设备ID")
						return nil
					}
					device = v
				}
			}
			if (parts[2] != "codex" && parts[2] != "claude") || device == nil || !s.deviceValid(device) || !device.Capabilities[parts[2]].Available {
				reply("电脑或AI不可用，请先发送 电脑 并检查Agent")
				return nil
			}
			candidate := &Task{OwnerID: bot.UserID, BotID: bot.ID, SenderID: sender, DeviceID: device.ID, Workspace: parts[3], Policy: "read-only"}
			if !s.grant(st, candidate) {
				reply("没有该工作区的操作权限")
				return nil
			}
			chosen, err := s.selectChatSession(st, bot, sender, device, parts[2], parts[3])
			if err != nil {
				reply("会话容量已满，请清理历史任务后重试")
				return nil
			}
			if inEnvironment {
				mode.SessionID = chosen.ID
			}
			reply(fmt.Sprintf("已选择 %s / %s / %s，会话 %s", device.Name, chosen.Engine, chosen.Workspace, chosen.ID))
			return nil
		case "新会话":
			old := st.Sessions[st.Selections[key]]
			if old == nil {
				reply("先使用 <电脑> <AI> <工作区>")
				return nil
			}
			if len(st.Sessions) >= 1500 {
				reply("会话容量已满")
				return nil
			}
			v := *old
			v.ID = id("S")
			v.ProviderID = ""
			st.NextSession++
			v.Ordinal = st.NextSession
			st.Sessions[v.ID] = &v
			st.Selections[key] = v.ID
			if inEnvironment {
				mode.SessionID = v.ID
			}
			reply("已创建新会话 " + v.ID)
			return nil
		case "状态":
			lines := []string{}
			matched := []*Task{}
			for _, t := range st.Tasks {
				if t.BotID == bot.ID && t.SenderID == sender && (len(parts) == 1 || t.ID == parts[1]) {
					matched = append(matched, t)
				}
			}
			sort.Slice(matched, func(i, j int) bool {
				if matched[i].CreatedAt == matched[j].CreatedAt {
					return matched[i].ID > matched[j].ID
				}
				return matched[i].CreatedAt > matched[j].CreatedAt
			})
			if len(matched) > 5 {
				matched = matched[:5]
			}
			for _, t := range matched {
				lines = append(lines, fmt.Sprintf("%s %s\n%s", t.ID, t.Status, bounded(t.Output, 4000)))
			}
			if len(lines) == 0 {
				reply("没有匹配的任务")
			} else {
				reply(bounded(strings.Join(lines, "\n"), 10000))
			}
			return nil
		case "停止":
			if len(parts) != 2 {
				reply("用法：停止 <任务号>")
				return nil
			}
			t := st.Tasks[parts[1]]
			if t == nil || t.BotID != bot.ID || t.SenderID != sender {
				reply("任务不存在或无操作权限")
				return nil
			}
			s.cancel(st, t)
			reply("已请求停止 " + t.ID + "；执行器确认前不代表已停止")
			return nil
		case "批准", "拒绝":
			if len(parts) != 2 {
				reply("请指定审批号")
				return nil
			}
			a := st.Approvals[parts[1]]
			if a == nil {
				reply("审批不存在")
				return nil
			}
			t := st.Tasks[a.TaskID]
			if t == nil || t.BotID != bot.ID || t.SenderID != sender || !s.grant(st, t) {
				reply("无审批权限")
				return nil
			}
			if e := s.resolve(st, a, t, parts[0] == "批准"); e != nil {
				reply("审批已过期或已处理")
			} else {
				reply("已记录审批 " + a.ID)
			}
			return nil
		}
		ses := st.Sessions[st.Selections[key]]
		if inEnvironment {
			ses = st.Sessions[mode.SessionID]
		}
		if ses == nil {
			// 1-step natural task execution: auto-connect if there is a single unambiguous online computer.
			device, online := s.autoPickOnlineDevice(st, bot, sender, content)
			if device == nil {
				if len(online) == 0 {
					reply("暂无在线的已授权电脑，请先在目标电脑运行 webot-agent connect。")
					return nil
				}
				return s.listDevicesReply(st, bot, sender, reply)
			}
			entered, msg, err := s.enterDeviceSession(st, bot, sender, device, "", "")
			if err != nil {
				return err
			}
			if msg != "" {
				reply(msg)
				return nil
			}
			ses = entered
		}
		if ses.OwnerID != bot.UserID || ses.BotID != bot.ID || ses.SenderID != sender {
			return ErrDenied
		}
		device := st.Devices[ses.DeviceID]
		if !s.deviceValid(device) || device.Status != "online" || device.LastSeen < s.now().Unix()-60 {
			reply("目标电脑离线，上线后请重新发送任务")
			return nil
		}
		if len(attachments) > 0 && !device.Capabilities[ses.Engine].SupportsAttachments {
			reply("当前电脑端不支持附件，请升级 webot-agent 至0.3.0或更高版本，再重新发送图片或文件。")
			return nil
		}
		if len(st.Tasks) >= MaxTasks || !canAdmit(st) {
			reply("任务容量已满，请清理历史后重试")
			return nil
		}
		if len(content) > 16000 {
			reply("任务文本过长，最多16000字节")
			return nil
		}
		t := &Task{ID: id("T"), OwnerID: bot.UserID, BotID: bot.ID, DeviceID: ses.DeviceID, SessionID: ses.ID, SenderID: sender, Engine: ses.Engine, Workspace: ses.Workspace, Policy: "read-only", Prompt: content, Status: "queued", CreatedAt: s.now().Unix(), UpdatedAt: s.now().Unix(), TraceID: traceID}
		t.Attachments, t.AttachmentSources, t.SourceMessageDBID = attachments, attachmentSources, sourceMsgDBID
		for _, g := range st.Grants {
			if g.BotID == bot.ID && g.SenderID == sender && g.DeviceID == ses.DeviceID && g.Workspace == ses.Workspace {
				t.Policy = g.Policy
			}
		}
		if !s.grant(st, t) {
			reply("工作区授权已撤销")
			return nil
		}
		if strings.HasPrefix(t.Prompt, "只读 ") {
			t.Policy = "read-only"
			t.Prompt = strings.TrimSpace(strings.TrimPrefix(t.Prompt, "只读 "))
		}
		st.Tasks[t.ID] = t
		reply("任务 " + t.ID + " 已接收，等待目标电脑确认")
		return nil
	})
}

// Admission reserves worst-case JSON-escaped output, bounded approvals and final
// notification space for every in-flight task. Metadata retains a separate budget.
func canAdmit(st *State) bool {
	active := 0
	approvalSlots := len(st.Approvals)
	approvalsByTask := make(map[string]int)
	for _, approval := range st.Approvals {
		approvalsByTask[approval.TaskID]++
	}
	for _, t := range st.Tasks {
		if !terminal(t.Status) {
			active++
			if remaining := maxTaskApprovals - approvalsByTask[t.ID]; remaining > 0 {
				approvalSlots += remaining
			}
		}
	}
	if active >= 8 || approvalSlots+maxTaskApprovals > maxApprovals {
		return false
	}
	b, e := json.Marshal(st)
	return e == nil && len(b)+(active+1)*(768<<10) < 12<<20
}

func (s *Service) DeleteTask(owner, tid string) error {
	return s.change(func(st *State) error {
		t := st.Tasks[tid]
		if t == nil || t.OwnerID != owner {
			return ErrDenied
		}
		if _, e := s.authorizedBot(owner, t.BotID); e != nil {
			return e
		}
		if !terminal(t.Status) {
			return ErrConflict
		}
		delete(st.Tasks, tid)
		for k, a := range st.Approvals {
			if a.TaskID == tid {
				delete(st.Approvals, k)
			}
		}
		for k, n := range st.Notifications {
			if n.TaskID == tid {
				delete(st.Notifications, k)
			}
		}
		return nil
	})
}
