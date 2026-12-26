package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openilink/openilink-hub/internal/provider"
)

// Opt-in real HTTP/WebSocket -> actual Node Runtime contract test. The adapter,
// bot provider and ObjectStore are synthetic and no send worker is started.
func TestAIControlFilesActualNodeRuntime(t *testing.T) {
	if os.Getenv("WEBOT_AI_FILES_CROSS_TEST") != "1" {
		t.Skip("set WEBOT_AI_FILES_CROSS_TEST=1 after building agent to run the real Node file contract")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../tests/ai-control/files-client.mjs")
	if err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Wl6zOkAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	document := []byte("hello from WeChat attachment document canary\n")
	items := []provider.MessageItem{{Type: "image", FileName: "incoming.png", Media: &provider.Media{FileSize: int64(len(png))}}, {Type: "file", FileName: "incoming.txt", Media: &provider.Media{FileSize: int64(len(document))}}}
	e := newAttachmentAPIEnvWithFiles(t, items, map[int][]byte{0: png, 1: document})
	server := httptest.NewServer(e.handler)
	defer server.Close()
	root := t.TempDir()
	state := filepath.Join(root, "state")
	workspace := filepath.Join(root, "workspace")
	if err = os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	// The fixture already sent one durable hello to configure its workspace.
	// Preserve that sequence floor instead of simulating a lost Agent journal.
	journal, _ := json.Marshal(map[string]any{"version": 1, "seq": 1, "tasks": map[string]any{}, "outbox": []any{}, "inbox": map[string]any{}, "sessions": map[string]any{}, "identity": map[string]string{"server": server.URL, "device_id": e.device}})
	if err = os.WriteFile(filepath.Join(state, "journal.json"), journal, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_ = e.svc.Tick(ctx)
			}
		}
	}()
	defer func() { cancel(); <-workerDone }()
	cmd := exec.CommandContext(ctx, node, script)
	cmd.Env = append(os.Environ(), "WEBOT_FILES_SERVER="+server.URL, "WEBOT_FILES_DEVICE="+e.device, "WEBOT_FILES_TOKEN="+e.token, "WEBOT_FILES_STATE="+state, "WEBOT_FILES_WORKSPACE="+workspace)
	output, err := cmd.CombinedOutput()
	safeOutput := strings.ReplaceAll(string(output), e.token, "[device credential redacted]")
	if err != nil {
		task, _, _ := e.svc.Task(e.instOwner(t), e.task)
		journal, _ := os.ReadFile(filepath.Join(state, "journal.json"))
		var local struct {
			Tasks map[string]struct {
				State string `json:"state"`
				Error string `json:"error"`
			} `json:"tasks"`
		}
		_ = json.Unmarshal(journal, &local)
		t.Fatalf("actual Node file contract %v\nserverTask=%s error=%s local=%#v\n%s", err, task.Status, task.Error, local.Tasks, safeOutput)
	}
	if !bytes.Contains(output, []byte(`"ok":true`)) {
		t.Fatalf("Node did not report success: %s", safeOutput)
	}
	for attempt := 0; attempt < 50; attempt++ {
		task, _, err := e.svc.Task(e.instOwner(t), e.task)
		if err != nil {
			t.Fatal(err)
		}
		if len(task.Artifacts) == 2 && task.Artifacts[0].JobID != "" && task.Artifacts[1].JobID != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-workerDone
	workerDone = make(chan struct{})
	close(workerDone)
	task, _, err := e.svc.Task(e.instOwner(t), e.task)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "succeeded" || len(task.Artifacts) != 2 {
		t.Fatalf("file task status=%s artifactCount=%d", task.Status, len(task.Artifacts))
	}
	seen := map[string]bool{}
	for _, artifact := range task.Artifacts {
		if artifact.JobID == "" || artifact.Status != "queued" {
			t.Fatalf("artifact lacked queued receipt %#v", artifact)
		}
		data, err := e.server.readAIArtifact(artifact)
		if err != nil {
			t.Fatal(err)
		}
		if artifact.Kind == "image" {
			if !bytes.Equal(data, png) {
				t.Fatal("original image changed")
			}
			seen["image"] = true
		} else {
			if string(data) != "generated from 2 attachments\n" {
				t.Fatal("generated report changed")
			}
			seen["file"] = true
		}
		job, err := e.db.GetSendJob(artifact.JobID)
		if err != nil {
			t.Fatal(err)
		}
		var payload sendRequest
		if err = json.Unmarshal(job.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.To != "wx-owner" {
			t.Fatal("artifact recipient changed")
		}
	}
	jobs, err := e.db.ListSendJobs(e.bot.ID, "", 0, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, metadata := range jobs {
		job, err := e.db.GetSendJob(metadata.ID)
		if err != nil {
			t.Fatal(err)
		}
		var payload sendRequest
		_ = json.Unmarshal(job.Payload, &payload)
		if payload.Base64 != "" {
			count++
		}
	}
	if count != 2 || !seen["image"] || !seen["file"] {
		t.Fatalf("media job duplicates or missing kinds count=%d", count)
	}
	t.Log(safeOutput)
}
