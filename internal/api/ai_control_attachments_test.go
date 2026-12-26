package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/aicontrol"
	"github.com/openilink/openilink-hub/internal/bot"
	"github.com/openilink/openilink-hub/internal/config"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
	"github.com/openilink/openilink-hub/internal/store/sqlite"
)

type attachmentProvider struct {
	mockProvider
	downloaded int
	media      *provider.Media
}

func (p *attachmentProvider) DownloadMedia(_ context.Context, media *provider.Media) ([]byte, error) {
	p.downloaded++
	copy := *media
	p.media = &copy
	return []byte("verified-source-file"), nil
}

type attachmentAPIEnv struct {
	server                     *Server
	svc                        *aicontrol.Service
	db                         *sqlite.DB
	bot                        *store.Bot
	device, token, epoch, task string
	attachment                 string
	handler                    http.Handler
	provider                   *attachmentProvider
}

func newAttachmentAPIEnv(t *testing.T) *attachmentAPIEnv {
	return newAttachmentAPIEnvWithFiles(t, nil, nil)
}

func newAttachmentAPIEnvWithFiles(t *testing.T, sourceItems []provider.MessageItem, files map[int][]byte) *attachmentAPIEnv {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "attachments.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	u, err := db.CreateUser("attachments", "Attachments")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.CreateBot(u.ID, "test", "attachment-test", "", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = db.UpdateBotAIControlEnabled(b.ID, true); err != nil {
		t.Fatal(err)
	}
	b, err = db.GetBot(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	fake := &attachmentProvider{}
	provider.Register("attachment-test", func() provider.Provider { return fake })
	manager := bot.NewManager(db, nil, nil, "http://localhost")
	if err = manager.StartBot(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.StopAll)
	s := &Server{Store: db, Config: &config.Config{RPOrigin: "http://localhost"}, AIArtifactDir: filepath.Join(t.TempDir(), "blobs"), ObjectStore: newMockObjectStore(), BotManager: manager}
	svc, err := s.aiControl()
	if err != nil {
		t.Fatal(err)
	}
	_, code, err := svc.CreateConnectionPairing(u.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	pair, claim, _, err := svc.Claim(code, "Mac", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	device, token, _, err := svc.Complete(pair, claim)
	if err != nil {
		t.Fatal(err)
	}
	welcome, err := svc.Attach(device, func(aicontrol.Envelope) bool { return true }, func() {})
	if err != nil {
		t.Fatal(err)
	}
	err = svc.Receive(device, welcome.Epoch, aicontrol.Envelope{V: 1, Type: "device.hello", EventID: "attachment-hello", DeviceID: device, Epoch: welcome.Epoch, Seq: 1, Data: json.RawMessage(`{"capabilities":{"codex":{"available":true,"supports_approval":true,"supports_attachments":true}},"workspaces":[{"alias":"project","policy":"workspace-write"}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.PutGrant(u.ID, aicontrol.Grant{BotID: b.ID, DeviceID: device, SenderID: "wx-owner", Workspace: "project", Policy: "workspace-write"}); err != nil {
		t.Fatal(err)
	}
	if err = svc.HandleMessage(b, "wx-owner", "text", "使用 Mac codex project", "select", 0); err != nil {
		t.Fatal(err)
	}
	if sourceItems == nil {
		sourceItems = []provider.MessageItem{{Type: "file", FileName: "incoming.txt", Media: &provider.Media{EncryptQueryParam: "verified-eqp", AESKey: "verified-key", URL: "http://untrusted.invalid/payload", FileSize: 20}}}
	}
	keys := map[string]string{}
	for index, data := range files {
		key := b.ID + "/test/incoming-" + strconv.Itoa(index)
		if _, err = s.ObjectStore.Put(context.Background(), key, http.DetectContentType(data), data); err != nil {
			t.Fatal(err)
		}
		keys[strconv.Itoa(index)] = key
	}
	items, _ := json.Marshal(sourceItems)
	mediaKeys, _ := json.Marshal(keys)
	external := int64(321)
	source, err := db.SaveMessage(&store.Message{BotID: b.ID, Direction: "inbound", MessageID: &external, FromUserID: "wx-owner", ItemList: items, MediaKeys: mediaKeys, ContextToken: "fake-context"})
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.HandleMessage(b, "wx-owner", "file", "", "321", source.ID); err != nil {
		t.Fatal(err)
	}
	if err = svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	tasks, err := svc.Tasks(u.ID, b.ID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks %#v %v", tasks, err)
	}
	mux := http.NewServeMux()
	s.registerAIControlRoutes(mux, http.NewServeMux())
	return &attachmentAPIEnv{server: s, svc: svc, db: db, bot: b, device: device, token: token, epoch: welcome.Epoch, task: tasks[0].ID, attachment: tasks[0].Attachments[0].ID, handler: mux, provider: fake}
}

func (e *attachmentAPIEnv) request(method, path string, data []byte, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewReader(data))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	return w
}
func artifactPath(task string, data []byte, name, kind string) string {
	digest := sha256.Sum256(data)
	return "/agent/v1/tasks/" + task + "/artifacts/" + hex.EncodeToString(digest[:]) + "?" + url.Values{"name": {name}, "kind": {kind}}.Encode()
}

func TestAIAttachmentDownloadUsesTrustedMediaAndChecksDeviceGrant(t *testing.T) {
	e := newAttachmentAPIEnv(t)
	path := "/agent/v1/tasks/" + e.task + "/attachments/" + e.attachment
	w := e.request("GET", path, nil, e.token)
	if w.Code != 200 || w.Body.String() != "verified-source-file" || e.provider.downloaded != 1 {
		t.Fatalf("download %d %s", w.Code, w.Body.String())
	}
	if e.provider.media.URL != "" || e.provider.media.EncryptQueryParam != "verified-eqp" || e.provider.media.AESKey != "verified-key" {
		t.Fatal("download trusted client URL or lost source transport")
	}
	hash := sha256.Sum256(w.Body.Bytes())
	if w.Header().Get("X-Content-SHA256") != hex.EncodeToString(hash[:]) || w.Header().Get("Content-Length") != "20" || !strings.Contains(w.Header().Get("Content-Disposition"), "incoming.txt") {
		t.Fatalf("download headers %#v", w.Header())
	}
	for _, path := range []string{path + "?url=https://attacker.invalid", strings.Replace(path, "/"+e.attachment, "/other", 1)} {
		if w = e.request("GET", path, nil, e.token); w.Code == 200 {
			t.Fatal("invalid attachment source accepted")
		}
	}
	if w = e.request("GET", path, nil, ""); w.Code != 401 {
		t.Fatal("download lacked bearer auth")
	}
	_, code, err := e.svc.CreateConnectionPairing(e.instOwner(t), e.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	pair, claim, _, err := e.svc.Claim(code, "Other", strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	_, other, _, err := e.svc.Complete(pair, claim)
	if err != nil {
		t.Fatal(err)
	}
	if w = e.request("GET", path, nil, other); w.Code != 404 {
		t.Fatalf("other device download status %d", w.Code)
	}
	grants, err := e.svc.Grants(e.instOwner(t), e.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if err = e.svc.DeleteGrant(e.instOwner(t), g.ID); err != nil {
			t.Fatal(err)
		}
	}
	if w = e.request("GET", path, nil, e.token); w.Code != 404 {
		t.Fatalf("revoked grant download %d", w.Code)
	}
}
func (e *attachmentAPIEnv) instOwner(t *testing.T) string {
	t.Helper()
	b, err := e.db.GetBot(e.bot.ID)
	if err != nil {
		t.Fatal(err)
	}
	return b.UserID
}

func TestAIArtifactUploadQueuesTaskRecipientOnceAndKeepsReceipt(t *testing.T) {
	e := newAttachmentAPIEnv(t)
	data := []byte("generated result file")
	path := artifactPath(e.task, data, "result.txt", "file")
	w := e.request("PUT", path, data, e.token)
	if w.Code != 200 {
		t.Fatalf("upload %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Artifact aicontrol.Artifact `json:"artifact"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Artifact.Status != "pending" || response.Artifact.Size != int64(len(data)) {
		t.Fatalf("artifact %#v", response.Artifact)
	}
	if body, err := e.server.readAIArtifact(response.Artifact); err != nil || !bytes.Equal(body, data) {
		t.Fatal("managed artifact bytes mismatch")
	}
	if err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	w = e.request("PUT", path, data, e.token)
	if w.Code != 200 {
		t.Fatalf("retry %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &response)
	if response.Artifact.JobID == "" || response.Artifact.Status != "queued" {
		t.Fatalf("durable receipt %#v", response.Artifact)
	}
	job, err := e.db.GetSendJob(response.Artifact.JobID)
	if err != nil {
		t.Fatal(err)
	}
	var payload sendRequest
	if err = json.Unmarshal(job.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.Base64)
	if err != nil || !bytes.Equal(decoded, data) || payload.To != "wx-owner" || payload.Type != "file" || payload.FileName != "result.txt" {
		t.Fatalf("artifact send payload type=%s to=%s", payload.Type, payload.To)
	}
	jobs, err := e.db.ListSendJobs(e.bot.ID, "", 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, j := range jobs {
		full, loadErr := e.db.GetSendJob(j.ID)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		var p sendRequest
		_ = json.Unmarshal(full.Payload, &p)
		if p.Base64 != "" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("duplicate media jobs %d", count)
	}
	_, snapshot, err := e.db.LoadAIControlState()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(snapshot, []byte(payload.Base64)) {
		t.Fatal("base64 embedded in AI state snapshot")
	}
	if w = e.request("PUT", path+"&recipient=attacker", data, e.token); w.Code != 400 {
		t.Fatal("client recipient accepted")
	}
	if w = e.request("PUT", artifactPath(e.task, data, "../escape.txt", "file"), data, e.token); w.Code != 400 {
		t.Fatal("path traversal artifact name accepted")
	}
	unknown := []byte("arbitrary format canary\x00")
	if w = e.request("PUT", artifactPath(e.task, unknown, "iphone.heic", "image"), unknown, e.token); w.Code != 200 {
		t.Fatalf("unknown format was rejected instead of sent as file: %d", w.Code)
	}
	var generic struct {
		Artifact aicontrol.Artifact `json:"artifact"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &generic); err != nil || generic.Artifact.Kind != "file" {
		t.Fatal("unsupported native image was not preserved as a generic file")
	}
	if body, err := e.server.readAIArtifact(generic.Artifact); err != nil || !bytes.Equal(body, unknown) {
		t.Fatal("generic format bytes changed")
	}
	if w = e.request("PUT", strings.Replace(path, response.Artifact.ID, strings.Repeat("0", 64), 1), data, e.token); w.Code != 400 {
		t.Fatal("hash mismatch accepted")
	}
}

func TestAIArtifactStorageBoundsSymlinksAndExpiry(t *testing.T) {
	e := newAttachmentAPIEnv(t)
	data := []byte("new bytes")
	path := artifactPath(e.task, data, "result.txt", "file")
	if err := os.MkdirAll(e.server.AIArtifactDir, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(e.server.AIArtifactDir, strings.Repeat("f", 64))
	f, err := os.Create(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(aicontrol.MaxArtifactStoreBytes); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	w := e.request("PUT", path, data, e.token)
	if w.Code != 429 {
		t.Fatalf("global capacity status %d %s", w.Code, w.Body.String())
	}
	past := time.Now().Add(-8 * 24 * time.Hour)
	if err = os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	w = e.request("PUT", path, data, e.token)
	if w.Code != 200 {
		t.Fatalf("expiry GC did not free capacity %d %s", w.Code, w.Body.String())
	}
	if _, err = os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("expired orphan blob retained")
	}
	info, err := os.Stat(filepath.Join(e.server.AIArtifactDir, hexDigest(data)))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("artifact permissions")
	}
	other := []byte("symlink bytes")
	outside := filepath.Join(t.TempDir(), "outside")
	if err = os.WriteFile(outside, other, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(e.server.AIArtifactDir, hexDigest(other))); err != nil {
		t.Fatal(err)
	}
	if w = e.request("PUT", artifactPath(e.task, other, "other.txt", "file"), other, e.token); w.Code == 200 {
		t.Fatal("managed artifact symlink accepted")
	}
	r := httptest.NewRequest("PUT", path, io.NopCloser(strings.NewReader("tiny")))
	r.ContentLength = aicontrol.MaxAttachmentBytes + 1
	r.Header.Set("Authorization", "Bearer "+e.token)
	w = httptest.NewRecorder()
	e.handler.ServeHTTP(w, r)
	if w.Code != 413 {
		t.Fatalf("declared upload bound %d", w.Code)
	}
}
func hexDigest(data []byte) string { hash := sha256.Sum256(data); return hex.EncodeToString(hash[:]) }
