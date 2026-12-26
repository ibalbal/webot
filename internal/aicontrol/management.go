package aicontrol

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openilink/openilink-hub/internal/store"
)

// Owner identity comes from the account's authenticated QR binding, never from
// the latest contact or the first person to send a message.
func (s *Service) ensureOwnerGrants(st *State, bot *store.Bot) error {
	if bot == nil || !bot.AIControlEnabled {
		return ErrDenied
	}
	var credentials struct {
		UserID string `json:"ilink_user_id"`
	}
	_ = json.Unmarshal(bot.Credentials, &credentials)
	sender := strings.TrimSpace(credentials.UserID)
	if len(sender) > 256 {
		sender = ""
	}
	wanted := map[string]bool{}
	if sender != "" && (bot.Provider == "ilink" || bot.Provider == "mock") {
		for _, d := range st.Devices {
			if d.BotID != bot.ID || d.OwnerID != bot.UserID || d.Status == "revoked" || d.DeletedAt != 0 {
				continue
			}
			for _, w := range d.Workspaces {
				if !policy(w.Policy) {
					continue
				}
				gid := "owner_" + hash(bot.ID + ":" + d.ID + ":" + w.Alias)[:24]
				for k, g := range st.Grants {
					if g.BotID == bot.ID && g.SenderID == sender && g.DeviceID == d.ID && g.Workspace == w.Alias {
						gid = k
						break
					}
				}
				st.Grants[gid] = &Grant{ID: gid, OwnerID: bot.UserID, BotID: bot.ID, SenderID: sender, DeviceID: d.ID, Workspace: w.Alias, Policy: w.Policy, OwnerDefault: true}
				wanted[gid] = true
			}
		}
	}
	for k, g := range st.Grants {
		if g.BotID == bot.ID && g.OwnerDefault && !wanted[k] {
			delete(st.Grants, k)
		}
	}
	return nil
}

func (s *Service) syncOwnerGrantsForBot(bot *store.Bot) error {
	return s.change(func(st *State) error { return s.ensureOwnerGrants(st, bot) })
}

func (s *Service) UpdateDevice(owner, device, name, engine, workspace string) (Device, error) {
	var result Device
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || (engine != "" && engine != "codex" && engine != "claude") {
		return result, ErrConflict
	}
	err := s.change(func(st *State) error {
		d := st.Devices[device]
		if d == nil || d.OwnerID != owner || d.DeletedAt != 0 {
			return ErrDenied
		}
		if _, err := s.authorizedBot(owner, d.BotID); err != nil {
			return err
		}
		if engine != "" && !d.Capabilities[engine].Available {
			return ErrConflict
		}
		if workspace != "" {
			found := false
			for _, w := range d.Workspaces {
				if w.Alias == workspace {
					found = true
				}
			}
			if !found {
				return ErrConflict
			}
		}
		d.Name, d.DefaultEngine, d.DefaultWorkspace = name, engine, workspace
		result = *d
		return nil
	})
	return result, err
}

// Deleting a ticket invalidates remaining bootstrap credentials. An already
// bound computer and its execution history are independent of this record.
func (s *Service) DeletePairing(owner, pairing string) error {
	return s.change(func(st *State) error {
		p := st.Pairings[pairing]
		if p == nil || p.OwnerID != owner {
			return ErrDenied
		}
		if _, err := s.authorizedBot(owner, p.BotID); err != nil {
			return err
		}
		delete(st.Pairings, pairing)
		delete(st.CodeHashes, pairing)
		delete(st.ClaimHashes, pairing)
		return nil
	})
}

// DeleteDevice hides a computer while retaining a bounded tombstone and the
// execution/deduplication history needed to avoid replaying old tasks.
func (s *Service) DeleteDevice(owner, device string) error {
	err := s.change(func(st *State) error {
		d := st.Devices[device]
		if d == nil || d.OwnerID != owner {
			return ErrDenied
		}
		bot, e := s.store.GetBot(d.BotID)
		if e != nil || bot == nil || bot.UserID != owner {
			return ErrDenied
		}
		if d.DeletedAt != 0 {
			return nil
		}
		d.Status = "revoked"
		d.DeletedAt = s.now().Unix()
		delete(st.TokenHashes, device)
		for id, g := range st.Grants {
			if g.DeviceID == device {
				delete(st.Grants, id)
			}
		}
		for _, task := range st.Tasks {
			if task.DeviceID == device && !terminal(task.Status) {
				s.cancel(st, task)
			}
		}
		return nil
	})
	if err == nil {
		s.mu.Lock()
		peer, ok := s.peers[device]
		delete(s.peers, device)
		s.mu.Unlock()
		if ok {
			peer.close()
		}
	}
	return err
}
