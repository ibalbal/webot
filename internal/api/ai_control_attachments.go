package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/config"
)

func (s *Server) aiNativeDevice(w http.ResponseWriter, r *http.Request) (*aicontrol.Service, string) {
	if r.Header.Get("Origin") != "" || r.Header.Get("Authorization") == "" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		jsonError(w, "native device credential required", 401)
		return nil, ""
	}
	svc := s.aiService(w)
	if svc == nil {
		return nil, ""
	}
	d, err := svc.Authenticate(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	if err != nil {
		jsonError(w, "device credential invalid or revoked", 401)
		return nil, ""
	}
	return svc, d.ID
}

func (s *Server) reserveAIAttachment(w http.ResponseWriter) (func(), bool) {
	s.aiAttachmentOnce.Do(func() { s.aiAttachmentSlots = make(chan struct{}, 2) })
	select {
	case s.aiAttachmentSlots <- struct{}{}:
		return func() { <-s.aiAttachmentSlots }, true
	default:
		w.Header().Set("Retry-After", "2")
		jsonError(w, "attachment transfer capacity reached", 429)
		return nil, false
	}
}

func (s *Server) aiDownloadAttachment(w http.ResponseWriter, r *http.Request) {
	svc, device := s.aiNativeDevice(w, r)
	if svc == nil {
		return
	}
	if r.URL.RawQuery != "" {
		jsonError(w, "attachment query parameters are not allowed", 400)
		return
	}
	release, ok := s.reserveAIAttachment(w)
	if !ok {
		return
	}
	defer release()
	t, a, message, item, err := svc.TaskAttachment(device, r.PathValue("task"), r.PathValue("id"))
	if err != nil {
		aiError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var data []byte
	keys := map[string]string{}
	_ = json.Unmarshal(message.MediaKeys, &keys)
	index := t.AttachmentSources[a.ID]
	key := keys[strconv.Itoa(index)]
	if key != "" && s.ObjectStore != nil {
		if !strings.HasPrefix(key, t.BotID+"/") || filepath.IsAbs(key) || strings.Contains(key, "\\") {
			jsonError(w, "invalid stored attachment key", 409)
			return
		}
		for _, part := range strings.Split(key, "/") {
			if part == ".." || part == "." {
				jsonError(w, "invalid stored attachment key", 409)
				return
			}
		}
		data, err = s.ObjectStore.Get(ctx, key)
	} else if s.BotManager != nil {
		instance, ok := s.BotManager.GetInstance(t.BotID)
		if !ok {
			jsonError(w, "bot not connected", 503)
			return
		}
		// Stored transport material is authoritative. Never follow a user URL or
		// a media URL rewritten to the dashboard proxy by background processing.
		media := *item.Media
		media.URL = ""
		media.StorageKey = ""
		media.ThumbURL = ""
		if media.EncryptQueryParam == "" || media.AESKey == "" {
			jsonError(w, "attachment transport unavailable", 409)
			return
		}
		data, err = instance.Provider.DownloadMedia(ctx, &media)
	} else {
		jsonError(w, "attachment storage unavailable", 503)
		return
	}
	if err != nil {
		jsonError(w, "attachment download failed", 502)
		return
	}
	if len(data) == 0 || int64(len(data)) > aicontrol.MaxAttachmentBytes {
		jsonError(w, "attachment exceeds 20 MiB or is empty", 413)
		return
	}
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	if err = svc.RecordAttachmentDownload(device, t.ID, a.ID, digest, int64(len(data))); err != nil {
		aiError(w, err)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
	w.Header().Set("X-Content-SHA256", digest)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Server) aiArtifactRoot() string {
	if s.AIArtifactDir != "" {
		return s.AIArtifactDir
	}
	return filepath.Join(config.DataDir(), "ai-control-artifacts")
}

func (s *Server) readAIArtifact(a aicontrol.Artifact) ([]byte, error) {
	if !aicontrol.ValidArtifactID(a.ID) || a.ID != a.SHA256 || a.Size <= 0 || a.Size > aicontrol.MaxAttachmentBytes {
		return nil, aicontrol.ErrConflict
	}
	rootInfo, err := os.Lstat(s.aiArtifactRoot())
	if err != nil {
		return nil, err
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, aicontrol.ErrConflict
	}
	path := filepath.Join(s.aiArtifactRoot(), a.ID)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != a.Size {
		return nil, aicontrol.ErrConflict
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, aicontrol.MaxAttachmentBytes+1))
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != a.Size || hex.EncodeToString(hash[:]) != a.ID {
		return nil, aicontrol.ErrConflict
	}
	return data, nil
}

// Caller holds aiArtifactMu. Files are keyed by content hash and atomically linked
// into place; names supplied by a model never become filesystem paths.
func (s *Server) saveAIArtifact(a aicontrol.Artifact, data []byte) (bool, error) {
	root := s.aiArtifactRoot()
	if err := os.MkdirAll(root, 0700); err != nil {
		return false, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, aicontrol.ErrConflict
	}
	if _, err = os.Lstat(filepath.Join(root, a.ID)); err == nil {
		_, err = s.readAIArtifact(a)
		return false, err
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, err
	}
	var total int64
	for _, entry := range entries {
		if aicontrol.ValidArtifactID(entry.Name()) {
			info, err := entry.Info()
			if err != nil {
				return false, err
			}
			if !info.Mode().IsRegular() {
				return false, aicontrol.ErrConflict
			}
			total += info.Size()
		}
	}
	if total+int64(len(data)) > aicontrol.MaxArtifactStoreBytes {
		return false, aicontrol.ErrCapacity
	}
	f, err := os.CreateTemp(root, ".upload-")
	if err != nil {
		return false, err
	}
	temporary := f.Name()
	defer os.Remove(temporary)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err = os.Link(temporary, filepath.Join(root, a.ID)); err != nil {
		return false, err
	}
	dir, err := os.Open(root)
	if err == nil {
		err = dir.Sync()
		_ = dir.Close()
	}
	return true, err
}

func (s *Server) aiUploadArtifact(w http.ResponseWriter, r *http.Request) {
	svc, device := s.aiNativeDevice(w, r)
	if svc == nil {
		return
	}
	taskID, id := r.PathValue("task"), r.PathValue("id")
	query, err := urlQuery(r)
	if err != nil {
		jsonError(w, "invalid artifact parameters", 400)
		return
	}
	name, kind := query["name"], query["kind"]
	if !aicontrol.ValidArtifactID(id) || (kind != "image" && kind != "file") || name == "" || name != aicontrol.SafeAttachmentName(name, "artifact.bin") {
		jsonError(w, "invalid artifact name, kind or hash", 400)
		return
	}
	if err = svc.AuthorizeArtifact(device, taskID); err != nil {
		aiError(w, err)
		return
	}
	release, ok := s.reserveAIAttachment(w)
	if !ok {
		return
	}
	defer release()
	if r.ContentLength > aicontrol.MaxAttachmentBytes {
		jsonError(w, "artifact exceeds 20 MiB", 413)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, aicontrol.MaxAttachmentBytes))
	if err != nil {
		jsonError(w, "artifact exceeds 20 MiB or body is invalid", 413)
		return
	}
	if len(data) == 0 {
		jsonError(w, "artifact is empty", 400)
		return
	}
	hash := sha256.Sum256(data)
	if hex.EncodeToString(hash[:]) != id {
		jsonError(w, "artifact SHA-256 mismatch", 400)
		return
	}
	ct := http.DetectContentType(data)
	// Preserve any uploaded format. When it cannot be displayed as a native
	// WeChat image, send it as a file instead of rejecting it by MIME/extension.
	if kind == "image" && (!strings.HasPrefix(ct, "image/") || ct == "image/svg+xml") {
		kind = "file"
	}
	a := aicontrol.Artifact{ID: id, SHA256: id, Name: name, Kind: kind, MIMEType: ct, Size: int64(len(data))}
	s.aiArtifactMu.Lock()
	defer s.aiArtifactMu.Unlock()
	if err = s.cleanAIArtifactsLocked(svc); err != nil {
		jsonError(w, "artifact storage unavailable", 503)
		return
	}
	created, err := s.saveAIArtifact(a, data)
	if err != nil {
		aiError(w, err)
		return
	}
	result, err := svc.AddArtifact(device, taskID, a)
	if err != nil {
		if created {
			_ = os.Remove(filepath.Join(s.aiArtifactRoot(), id))
		}
		aiError(w, err)
		return
	}
	aiJSON(w, map[string]any{"artifact": result})
}

func urlQuery(r *http.Request) (map[string]string, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 2 {
		return nil, aicontrol.ErrConflict
	}
	result := map[string]string{}
	for key, values := range q {
		if (key != "name" && key != "kind") || len(values) != 1 {
			return nil, aicontrol.ErrConflict
		}
		result[key] = values[0]
	}
	return result, nil
}

func (s *Server) cleanAIArtifactsLocked(svc *aicontrol.Service) error {
	ids, err := svc.RetainedArtifactIDs()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(s.aiArtifactRoot())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	cut := time.Now().Add(-7 * 24 * time.Hour)
	for _, entry := range entries {
		if !aicontrol.ValidArtifactID(entry.Name()) && !strings.HasPrefix(entry.Name(), ".upload-") {
			continue
		}
		if ids[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cut) {
			if err = os.Remove(filepath.Join(s.aiArtifactRoot(), entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) runAIArtifactGC(ctx context.Context, svc *aicontrol.Service) {
	timer := time.NewTicker(time.Hour)
	defer timer.Stop()
	for {
		s.aiArtifactMu.Lock()
		_ = s.cleanAIArtifactsLocked(svc)
		s.aiArtifactMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
