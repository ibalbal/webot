package aicontrol

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

const MaxAttachmentBytes int64 = 20 << 20
const MaxTaskAttachmentBytes int64 = 40 << 20
const MaxTaskAttachments = 8
const MaxArtifactStoreBytes int64 = 256 << 20

type Attachment struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	MIMEType string `json:"mime_type"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
}

type Artifact struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	MIMEType  string `json:"mime_type"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Status    string `json:"status"`
	JobID     string `json:"job_id,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

var artifactHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

func ValidArtifactID(id string) bool { return artifactHash.MatchString(id) }

func SafeAttachmentName(value, fallback string) string {
	value = filepath.Base(strings.ReplaceAll(value, "\\", "/"))
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
	value = strings.TrimSpace(value)
	if value == "" || value == "." || value == ".." || value == "/" {
		value = fallback
	}
	return bounded(value, 180)
}

func mediaKind(kind string) bool {
	return kind == "image" || kind == "file" || kind == "video" || kind == "voice"
}

func attachmentMIME(kind, name string) string {
	return "application/octet-stream"
}

// Attachment metadata always comes from a stored, authenticated inbound message.
// Event-supplied items, URLs, encryption keys and filesystem paths are ignored.
func (s *Service) sourceAttachments(bot *store.Bot, sender, messageID string, sourceID int64) ([]Attachment, map[string]int, error) {
	if sourceID <= 0 {
		return nil, nil, nil
	}
	message, err := s.store.GetMessage(sourceID)
	if err != nil || message == nil || message.BotID != bot.ID || message.FromUserID != sender || message.Direction != "inbound" || message.GroupID != "" {
		return nil, nil, ErrDenied
	}
	if message.MessageID != nil && fmt.Sprint(*message.MessageID) != messageID {
		return nil, nil, ErrDenied
	}
	var items []provider.MessageItem
	if json.Unmarshal(message.ItemList, &items) != nil {
		return nil, nil, ErrConflict
	}
	attachments := []Attachment{}
	sources := map[string]int{}
	var total int64
	for index, item := range items {
		if !mediaKind(item.Type) {
			continue
		}
		if item.Media == nil || item.Media.FileSize < 0 || item.Media.FileSize > MaxAttachmentBytes {
			return nil, nil, ErrCapacity
		}
		total += item.Media.FileSize
		if total > MaxTaskAttachmentBytes || len(attachments) >= MaxTaskAttachments {
			return nil, nil, ErrCapacity
		}
		ext := map[string]string{"image": ".jpg", "video": ".mp4", "voice": ".silk", "file": ".bin"}[item.Type]
		id := fmt.Sprintf("a%d_%d", sourceID, index+1)
		name := SafeAttachmentName(item.FileName, fmt.Sprintf("%s-%d%s", item.Type, index+1, ext))
		attachments = append(attachments, Attachment{ID: id, Name: name, Kind: item.Type, MIMEType: attachmentMIME(item.Type, name), Size: item.Media.FileSize})
		sources[id] = index
	}
	return attachments, sources, nil
}

func (s *Service) attachmentTask(st *State, deviceID, taskID string, requireActive bool) (*Task, error) {
	t := st.Tasks[taskID]
	if t == nil || t.DeviceID != deviceID || !s.deviceValid(st.Devices[deviceID]) || !s.grant(st, t) {
		return nil, ErrDenied
	}
	if requireActive && t.Status != "dispatched" && t.Status != "running" && t.Status != "waiting_approval" {
		return nil, ErrConflict
	}
	if t.CreatedAt < s.now().Unix()-7*86400 {
		return nil, ErrExpired
	}
	return t, nil
}

// TaskAttachment returns the trusted source item only to that task's own device.
func (s *Service) TaskAttachment(deviceID, taskID, attachmentID string) (Task, Attachment, *store.Message, provider.MessageItem, error) {
	var task Task
	var attachment Attachment
	var message *store.Message
	var item provider.MessageItem
	err := s.read(func(st *State) error {
		t, err := s.attachmentTask(st, deviceID, taskID, true)
		if err != nil {
			return err
		}
		index, ok := t.AttachmentSources[attachmentID]
		if !ok {
			return ErrDenied
		}
		found := false
		for _, a := range t.Attachments {
			if a.ID == attachmentID {
				attachment = a
				found = true
			}
		}
		if !found {
			return ErrDenied
		}
		message, err = s.store.GetMessage(t.SourceMessageDBID)
		if err != nil || message == nil || message.BotID != t.BotID || message.FromUserID != t.SenderID || message.Direction != "inbound" || message.GroupID != "" {
			return ErrDenied
		}
		var items []provider.MessageItem
		if json.Unmarshal(message.ItemList, &items) != nil || index < 0 || index >= len(items) {
			return ErrConflict
		}
		item = items[index]
		if item.Type != attachment.Kind || item.Media == nil || item.Media.FileSize > MaxAttachmentBytes {
			return ErrConflict
		}
		task = *t
		return nil
	})
	return task, attachment, message, item, err
}

func (s *Service) RecordAttachmentDownload(deviceID, taskID, attachmentID, sha string, size int64) error {
	if !ValidArtifactID(sha) || size <= 0 || size > MaxAttachmentBytes {
		return ErrCapacity
	}
	return s.change(func(st *State) error {
		t, err := s.attachmentTask(st, deviceID, taskID, true)
		if err != nil {
			return err
		}
		var total int64
		found := false
		for _, a := range t.Attachments {
			if a.ID != attachmentID {
				total += a.Size
			}
		}
		if total+size > MaxTaskAttachmentBytes {
			return ErrCapacity
		}
		for i, a := range t.Attachments {
			if a.ID == attachmentID {
				if a.SHA256 != "" && (a.SHA256 != sha || a.Size != size) {
					return ErrConflict
				}
				t.Attachments[i].SHA256 = sha
				t.Attachments[i].Size = size
				found = true
			}
		}
		if !found {
			return ErrDenied
		}
		return nil
	})
}

func (s *Service) AuthorizeArtifact(deviceID, taskID string) error {
	return s.read(func(st *State) error { _, err := s.attachmentTask(st, deviceID, taskID, false); return err })
}

func (s *Service) AddArtifact(deviceID, taskID string, artifact Artifact) (Artifact, error) {
	var result Artifact
	if !ValidArtifactID(artifact.ID) || artifact.SHA256 != artifact.ID || artifact.Size <= 0 || artifact.Size > MaxAttachmentBytes || (artifact.Kind != "image" && artifact.Kind != "file") || artifact.Name != SafeAttachmentName(artifact.Name, "artifact.bin") || len(artifact.MIMEType) > 120 {
		return result, ErrConflict
	}
	err := s.change(func(st *State) error {
		t, err := s.attachmentTask(st, deviceID, taskID, false)
		if err != nil {
			return err
		}
		for _, old := range t.Artifacts {
			if old.ID == artifact.ID {
				if old.Name != artifact.Name || old.Kind != artifact.Kind || old.MIMEType != artifact.MIMEType || old.Size != artifact.Size || old.SHA256 != artifact.SHA256 {
					return ErrConflict
				}
				result = old
				return nil
			}
		}
		if _, err = s.attachmentTask(st, deviceID, taskID, true); err != nil {
			return err
		}
		var bytes int64
		for _, a := range t.Artifacts {
			bytes += a.Size
		}
		if len(t.Artifacts) >= MaxTaskAttachments || bytes+artifact.Size > MaxTaskAttachmentBytes {
			return ErrCapacity
		}
		global := map[string]int64{}
		for _, task := range st.Tasks {
			for _, a := range task.Artifacts {
				global[a.ID] = a.Size
			}
		}
		global[artifact.ID] = artifact.Size
		bytes = 0
		for _, size := range global {
			bytes += size
		}
		if bytes > MaxArtifactStoreBytes {
			return ErrCapacity
		}
		artifact.Status = "pending"
		artifact.CreatedAt = s.now().Unix()
		t.Artifacts = append(t.Artifacts, artifact)
		key := "ai:" + taskID + ":artifact:" + artifact.ID
		s.notification(st, key, t.BotID, t.SenderID, t.ID, "", t.TraceID)
		st.Notifications[key].ArtifactID = artifact.ID
		result = artifact
		return nil
	})
	return result, err
}

func (s *Service) NotificationArtifact(notification Notification) (Artifact, error) {
	var result Artifact
	err := s.read(func(st *State) error {
		t := st.Tasks[notification.TaskID]
		if t == nil || t.BotID != notification.BotID || t.SenderID != notification.SenderID {
			return ErrDenied
		}
		for _, a := range t.Artifacts {
			if a.ID == notification.ArtifactID {
				result = a
				return nil
			}
		}
		return ErrDenied
	})
	return result, err
}

// Retain unexpired task artifacts and unfinished notification jobs. File cleanup
// uses this set so a queued durable delivery cannot lose its source file.
func (s *Service) RetainedArtifactIDs() (map[string]bool, error) {
	ids := map[string]bool{}
	err := s.read(func(st *State) error {
		for _, t := range st.Tasks {
			for _, a := range t.Artifacts {
				ids[a.ID] = true
			}
		}
		return nil
	})
	return ids, err
}
