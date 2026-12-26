package aicontrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Attach fences replaced connections using a persisted epoch. Device authentication
// is separate from the installation credential used by ordinary App WebSockets.
func (s *Service) Attach(device string, send func(Envelope) bool, closeFn func()) (Envelope, error) {
	epoch := id("epoch_")
	e := s.change(func(st *State) error {
		d := st.Devices[device]
		if !s.deviceValid(d) {
			return ErrDenied
		}
		d.Epoch = epoch
		d.Status = "offline"
		d.LastSeen = s.now().Unix()
		return nil
	})
	if e != nil {
		return Envelope{}, e
	}
	s.mu.Lock()
	st, _, e := s.load()
	if e != nil || st.Devices[device] == nil || st.Devices[device].Epoch != epoch {
		s.mu.Unlock()
		return Envelope{}, ErrConflict
	}
	old, exists := s.peers[device]
	s.peers[device] = peer{epoch: epoch, send: send, close: closeFn}
	s.mu.Unlock()
	if exists {
		old.close()
	}
	f := frame("device.welcome", id("welcome_"), map[string]any{"protocol_version": 1})
	f.DeviceID = device
	f.Epoch = epoch
	return f, nil
}
func (s *Service) Detach(device, epoch string) {
	s.mu.Lock()
	if p, ok := s.peers[device]; ok && p.epoch == epoch {
		delete(s.peers, device)
	}
	s.mu.Unlock()
	_ = s.change(func(st *State) error {
		d := st.Devices[device]
		if d != nil && d.Epoch == epoch && d.Status != "revoked" {
			d.Status = "offline"
		}
		return nil
	})
}
func (s *Service) Receive(device, epoch string, e Envelope) error {
	if e.V != 1 || e.DeviceID != device || e.Epoch != epoch || len(e.EventID) > 128 || len(e.TaskID) > 128 {
		return ErrConflict
	}
	return s.change(func(st *State) error {
		d := st.Devices[device]
		if !s.deviceValid(d) || d.Epoch != epoch {
			return ErrDenied
		}
		d.LastSeen = s.now().Unix()
		if e.Type == "heartbeat" || e.Type == "event.ack" {
			return nil
		}
		if e.EventID == "" || e.Seq <= 0 {
			return ErrConflict
		}
		key := device + ":" + e.EventID
		fp := hash(fmt.Sprintf("%s|%s|%s|%d|%s", e.Type, e.TaskID, e.SessionID, e.Seq, e.Data))
		if old, ok := st.Events[key]; ok {
			if old.Fingerprint != fp {
				return ErrConflict
			}
			return nil
		}
		if e.Seq <= st.DeviceSeq[device] {
			return nil
		}
		if len(st.Events) > 50000 {
			return ErrCapacity
		}
		var data struct {
			AgentVersion    string                `json:"agent_version"`
			Capabilities    map[string]Capability `json:"capabilities"`
			Workspaces      []Workspace           `json:"workspaces"`
			Text            string                `json:"text"`
			Reset           bool                  `json:"reset"`
			Output          string                `json:"output"`
			OutputTruncated bool                  `json:"output_truncated"`
			Error           string                `json:"error"`
			Unknown         bool                  `json:"unknown"`
			ProviderID      string                `json:"provider_session_id"`
			ApprovalID      string                `json:"approval_id"`
			Summary         string                `json:"summary"`
		}
		if len(e.Data) > 0 && json.Unmarshal(e.Data, &data) != nil {
			return ErrConflict
		}
		if e.Type == "device.hello" {
			if len(data.Workspaces) > 32 || len(data.Capabilities) > 8 {
				return ErrCapacity
			}
			seen := map[string]bool{}
			for _, w := range data.Workspaces {
				if w.Alias == "" || len(w.Alias) > 64 || strings.ContainsAny(w.Alias, " /\\\t\r\n") || !policy(w.Policy) || seen[w.Alias] {
					return ErrConflict
				}
				seen[w.Alias] = true
			}
			d.Capabilities = data.Capabilities
			d.Workspaces = data.Workspaces
			d.Status = "online"
			b, err := s.authorizedBot(d.OwnerID, d.BotID)
			if err != nil {
				return err
			}
			if err = s.ensureOwnerGrants(st, b); err != nil {
				return err
			}
		} else {
			switch e.Type {
			case "task.accepted", "task.started", "output.delta", "approval.requested", "task.completed", "task.failed", "task.canceled":
			default:
				return ErrConflict
			}
			if e.TaskID == "" {
				return ErrConflict
			}
			t := st.Tasks[e.TaskID]
			if t == nil {
				// A retained Agent outbox can outlive a manually deleted task or
				// seven-day history cleanup. The authenticated/fenced device may
				// drain those late records without losing its valid credential.
				// They cannot recreate tasks or execute anything on the server.
				st.Events[key] = Receipt{At: s.now().Unix(), Fingerprint: fp, Seq: e.Seq}
				st.DeviceSeq[device] = e.Seq
				trimEvents(st, device)
				return nil
			}
			if t.DeviceID != device || (e.SessionID != "" && e.SessionID != t.SessionID) {
				return ErrDenied
			}
			if terminal(t.Status) && !(t.Status == "unknown" && (e.Type == "output.delta" || e.Type == "task.completed" || e.Type == "task.canceled" || e.Type == "task.failed")) { // Definitive late provider results may resolve an unknown receipt.
				st.Events[key] = Receipt{At: s.now().Unix(), Fingerprint: fp, Seq: e.Seq}
				st.DeviceSeq[device] = e.Seq
				return nil
			}
			// Existing in-flight output may be acknowledged after revocation; it never grants new execution. The scheduler sends cancellation.
			if data.ProviderID != "" {
				if len(data.ProviderID) > 256 {
					return ErrConflict
				}
				if ses := st.Sessions[t.SessionID]; ses != nil {
					if ses.ProviderID != "" && ses.ProviderID != data.ProviderID {
						return ErrConflict
					}
					ses.ProviderID = data.ProviderID
				}
			}
			switch e.Type {
			case "task.accepted":
				if t.Status != "dispatched" && t.Status != "cancel_requested" {
					return ErrConflict
				}
				if t.Status != "cancel_requested" {
					t.Status = "running"
				}
			case "task.started":
				if t.Status != "running" && t.Status != "dispatched" && t.Status != "cancel_requested" {
					return ErrConflict
				}
				if t.Status != "cancel_requested" {
					t.Status = "running"
				}
				s.notification(st, "ai:"+t.ID+":started:1", t.BotID, t.SenderID, t.ID, "任务 "+t.ID+" 已开始", t.TraceID)
			case "output.delta":
				if t.Status == "queued" {
					return ErrConflict
				}
				if data.Reset {
					t.Output = ""
				}
				t.Output = bounded(t.Output+data.Text, MaxOutput)
			case "approval.requested":
				if t.Status == "cancel_requested" {
					break
				}
				if data.ApprovalID == "" || len(data.ApprovalID) > 128 || len(data.Summary) > 2000 {
					return ErrConflict
				}
				if old := st.Approvals[data.ApprovalID]; old != nil {
					if old.TaskID != t.ID || old.Summary != data.Summary {
						return ErrConflict
					}
				} else {
					count := 0
					for _, a := range st.Approvals {
						if a.TaskID == t.ID {
							count++
						}
					}
					if count >= maxTaskApprovals {
						// Old/misbehaving clients must not poison their durable outbox
						// by replaying an unacknowledgeable ninth approval forever.
						// Commit this event and request a reliable stop; cancellation
						// also denies any outstanding local permission callback.
						t.Status = "cancel_requested"
						t.Error = "任务审批次数已达上限，已请求停止；请确认后创建新任务"
						break
					}
					if len(st.Approvals) >= maxApprovals {
						// Capacity exhaustion must still commit this event so that
						// old clients can drain their outbox and confirm cancellation.
						t.Status = "cancel_requested"
						t.Error = "审批记录容量已满，已请求停止；请清理终态任务后重新发送"
						break
					}
					st.Approvals[data.ApprovalID] = &Approval{ID: data.ApprovalID, TaskID: t.ID, Summary: data.Summary, Status: "pending", ExpiresAt: s.now().Unix() + 300}
				}
				t.Status = "waiting_approval"
				s.notification(st, "ai:"+t.ID+":approval:"+hash(data.ApprovalID), t.BotID, t.SenderID, t.ID, fmt.Sprintf("任务 %s 需要审批 %s：\n%s\n回复 批准 %s 或 拒绝 %s，5分钟内有效。", t.ID, data.ApprovalID, bounded(data.Summary, 5000), data.ApprovalID, data.ApprovalID), t.TraceID)
			case "task.completed":
				if t.Status == "queued" || t.Status == "dispatched" {
					return ErrConflict
				}
				t.Status = "succeeded"
				t.Error = ""
				// A bounded completion preview must not overwrite the authoritative
				// final result already persisted from ordered output.delta chunks.
				if data.Output != "" && !data.OutputTruncated {
					t.Output = bounded(data.Output, MaxOutput)
				}
				s.finish(st, t)
			case "task.failed":
				t.Status = "failed"
				if data.Unknown {
					t.Status = "unknown"
				}
				t.Error = bounded(data.Error, 1000)
				s.finish(st, t)
			case "task.canceled":
				if t.Status == "queued" {
					return ErrConflict
				}
				t.Status = "canceled"
				s.finish(st, t)
			default:
				return ErrConflict
			}
			t.UpdatedAt = s.now().Unix()
		}
		st.Events[key] = Receipt{At: s.now().Unix(), Fingerprint: fp, Seq: e.Seq}
		st.DeviceSeq[device] = e.Seq
		trimEvents(st, device)
		return nil
	})
}
func (s *Service) Push(device string, e Envelope) bool {
	s.mu.Lock()
	p, ok := s.peers[device]
	s.mu.Unlock()
	if !ok {
		return false
	}
	e.DeviceID = device
	e.Epoch = p.epoch
	return p.send(e)
}
func (s *Service) Sync(device string) {
	var syncData any
	_ = s.read(func(st *State) error {
		tasks := []map[string]string{}
		approvals := []Approval{}
		for _, t := range st.Tasks {
			if t.DeviceID == device && !terminal(t.Status) {
				tasks = append(tasks, map[string]string{"id": t.ID, "status": t.Status})
			}
		}
		for _, a := range st.Approvals {
			t := st.Tasks[a.TaskID]
			if t != nil && t.DeviceID == device && !terminal(t.Status) {
				approvals = append(approvals, *a)
			}
		}
		syncData = map[string]any{"tasks": tasks, "approvals": approvals}
		return nil
	})
	s.Push(device, frame("state.sync", id("sync_"), syncData))
	s.flush(device)
}
func (s *Service) flush(device string) {
	frames := []Envelope{}
	err := s.change(func(st *State) error {
		frames = nil
		d := st.Devices[device]
		if d == nil || d.Status != "online" || !s.deviceValid(d) {
			return nil
		}
		tasks := []*Task{}
		for _, t := range st.Tasks {
			if t.DeviceID == device && !terminal(t.Status) {
				tasks = append(tasks, t)
			}
		}
		sort.Slice(tasks, func(i, j int) bool {
			if tasks[i].CreatedAt == tasks[j].CreatedAt {
				return tasks[i].ID < tasks[j].ID
			}
			return tasks[i].CreatedAt < tasks[j].CreatedAt
		})
		busy := map[string]bool{}
		for _, t := range tasks {
			if t.Status != "queued" {
				busy[t.Workspace] = true
			}
		}
		for _, t := range tasks {
			if len(t.Attachments) > 0 && (t.Status == "queued" || t.Status == "dispatched") && !st.Devices[device].Capabilities[t.Engine].SupportsAttachments {
				t.Status = "failed"
				t.Error = "电脑端不支持附件，请升级 webot-agent 至0.3.0或更高版本后重新提交"
				s.finish(st, t)
				continue
			}
			if !s.grant(st, t) && t.Status != "cancel_requested" {
				if t.Status == "queued" {
					t.Status = "canceled"
					s.finish(st, t)
					continue
				}
				t.Status = "cancel_requested"
			}
			if t.Status == "queued" && !busy[t.Workspace] {
				t.Status = "dispatched"
				t.ExpiresAt = s.now().Unix() + 60
				if ses := st.Sessions[t.SessionID]; ses != nil {
					t.InitialProviderID = ses.ProviderID
				}
				t.UpdatedAt = s.now().Unix()
				busy[t.Workspace] = true
			}
			if t.Status == "dispatched" {
				provider := t.InitialProviderID
				if t.SubmittedAttachments == nil && len(t.Attachments) > 0 {
					t.SubmittedAttachments = append([]Attachment{}, t.Attachments...)
				}
				f := frame("task.submit", "submit:"+t.ID, map[string]any{"engine": t.Engine, "workspace": t.Workspace, "prompt": t.Prompt, "policy": t.Policy, "provider_session_id": provider, "expires_at": t.ExpiresAt, "timeout_seconds": 1800, "attachments": t.SubmittedAttachments})
				f.TaskID = t.ID
				f.SessionID = t.SessionID
				frames = append(frames, f)
			} else if t.Status == "cancel_requested" {
				f := frame("task.cancel", "cancel:"+t.ID, map[string]any{})
				f.TaskID = t.ID
				f.SessionID = t.SessionID
				frames = append(frames, f)
			}
		}
		for _, a := range st.Approvals {
			t := st.Tasks[a.TaskID]
			if t != nil && t.DeviceID == device && !terminal(t.Status) && a.Status != "pending" {
				f := frame("approval.resolve", "resolve:"+a.ID, map[string]any{"approval_id": a.ID, "allow": a.Allow})
				f.TaskID = t.ID
				f.SessionID = t.SessionID
				frames = append(frames, f)
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	for _, f := range frames {
		s.Push(device, f)
	}
}
func (s *Service) Tick(ctx context.Context) error {
	now := s.now().Unix()
	e := s.change(func(st *State) error {
		for _, d := range st.Devices {
			if d.Status == "online" && d.LastSeen < now-60 {
				d.Status = "offline"
			}
		}
		for _, a := range st.Approvals {
			if a.Status == "pending" && a.ExpiresAt <= now {
				a.Status = "expired"
				a.Allow = false
			}
		}
		for _, t := range st.Tasks {
			if terminal(t.Status) {
				continue
			}
			if t.Status == "queued" && t.CreatedAt < now-1800 {
				t.Status = "expired"
				t.Error = "排队等待超时，请确认后重新发送任务"
				s.finish(st, t)
			} else if t.Status == "dispatched" && t.ExpiresAt <= now {
				t.Status = "unknown"
				t.Error = "目标电脑未确认接收；不会自动重跑，请核对Agent状态"
				s.finish(st, t)
			} else if (t.Status == "running" || t.Status == "waiting_approval" || t.Status == "cancel_requested") && t.UpdatedAt < now-1900 {
				t.Status = "unknown"
				t.Error = "执行结果尚未确认，请核对目标电脑"
				s.finish(st, t)
			}
		}
		return nil
	})
	if e != nil {
		return e
	}
	s.mu.Lock()
	devices := []string{}
	for d := range s.peers {
		devices = append(devices, d)
	}
	s.mu.Unlock()
	for _, d := range devices {
		s.flush(d)
	}
	if s.notify == nil {
		return nil
	}
	notes := []Notification{}
	_ = s.read(func(st *State) error {
		for _, n := range st.Notifications {
			if n.Status == "pending" || n.Status == "queued" || n.Status == "preparing" || n.Status == "sending" {
				notes = append(notes, *n)
			}
		}
		return nil
	})
	sort.Slice(notes, func(i, j int) bool { return notes[i].CreatedAt < notes[j].CreatedAt })
	if len(notes) > 10 {
		notes = notes[:10]
	}
	for _, n := range notes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status, jid, err := s.notify(ctx, n)
		if err != nil {
			continue
		}
		_ = s.change(func(st *State) error {
			v := st.Notifications[n.ID]
			if v == nil {
				return nil
			}
			v.Status = status
			v.JobID = jid
			if t := st.Tasks[v.TaskID]; t != nil && v.ArtifactID != "" {
				for i, a := range t.Artifacts {
					if a.ID == v.ArtifactID {
						t.Artifacts[i].Status = status
						t.Artifacts[i].JobID = jid
					}
				}
			}
			if t := st.Tasks[v.TaskID]; t != nil && (v.ID == t.NotificationID || t.NotificationID == "" && v.ID == "ai:"+t.ID+":final:1") {
				t.NotificationStatus = status
				t.NotificationJobID = jid
			}
			return nil
		})
	}
	return nil
}
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.Close()
			return
		case <-ticker.C:
			_ = s.Tick(ctx)
		}
	}
}
func (s *Service) Close() {
	s.mu.Lock()
	ps := s.peers
	s.peers = map[string]peer{}
	s.mu.Unlock()
	for _, p := range ps {
		p.close()
	}
}
func IsDenied(err error) bool { return errors.Is(err, ErrDenied) }

func trimEvents(st *State, device string) {
	type entry struct {
		k   string
		seq int64
	}
	list := []entry{}
	for k, v := range st.Events {
		if strings.HasPrefix(k, device+":") {
			list = append(list, entry{k, v.Seq})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].seq > list[j].seq })
	for i := 64; i < len(list); i++ {
		delete(st.Events, list[i].k)
	}
}
