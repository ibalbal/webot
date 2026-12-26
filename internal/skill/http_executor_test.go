package skill

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestHTTPExecutor_SuccessHMACHeadersAndDefaults(t *testing.T) {
	const testSecret = "super-secret-token-xyz"
	var receivedReq ExecuteRequest
	var receivedBody []byte
	var gotHeaders http.Header

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		gotHeaders = r.Header.Clone()
		var err error
		receivedBody, err = io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(receivedBody, &receivedReq); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}
		// Omit "consume" to verify it defaults to true.
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"reply":"找到3部短剧","enter_session":true,"metadata":{"count":3}}`))
	}))
	defer srv.Close()

	exec := NewHTTPExecutor()
	skill := EffectiveSkill{
		Skill: Skill{
			ID:      "s-http",
			Slug:    "drama-search",
			Type:    SkillTypeHTTP,
			Enabled: true,
			HTTPConfig: &HTTPConfig{
				URL:             srv.URL + "/execute",
				Secret:          testSecret,
				AllowPrivateNet: true,
				TimeoutSec:      5,
				Headers: map[string]string{
					"X-Custom-Tenant": "acme",
					"Connection":      "close",       // hop-by-hop: must be ignored
					"X-Webot-Secret":  "spoofed-val", // reserved: must be overwritten by real Secret
				},
				ExtraConfig: map[string]any{"source": "v1"},
			},
		},
	}

	req := ExecuteRequest{
		RequestID:  "req-1",
		BotID:      "bot-1",
		SkillSlug:  "drama-search",
		Trigger:    "短剧",
		Query:      "斗破",
		RawContent: "短剧 斗破",
		MsgType:    "text",
		User: ExecuteUser{
			CustomerID: "cust-1",
			SenderID:   "wx-user-1",
			Plan:       PlanFree,
			Points:     10,
		},
	}

	resp, err := exec.Execute(context.Background(), req, skill)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if receivedReq.ProtocolVersion != ProtocolVersionV1 {
		t.Errorf("ProtocolVersion = %q, want %q", receivedReq.ProtocolVersion, ProtocolVersionV1)
	}
	if receivedReq.Query != "斗破" || receivedReq.ExtraConfig["source"] != "v1" {
		t.Errorf("unexpected received request: %+v", receivedReq)
	}
	if gotHeaders.Get("Content-Type") != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotHeaders.Get("Content-Type"))
	}
	if gotHeaders.Get("X-Custom-Tenant") != "acme" {
		t.Errorf("X-Custom-Tenant = %q, want acme", gotHeaders.Get("X-Custom-Tenant"))
	}
	if gotHeaders.Get("X-Webot-Secret") != testSecret {
		t.Errorf("X-Webot-Secret = %q, want %q", gotHeaders.Get("X-Webot-Secret"), testSecret)
	}
	wantSig := ComputeHMACSignature(testSecret, receivedBody)
	if gotHeaders.Get("X-Webot-Signature") != wantSig {
		t.Errorf("X-Webot-Signature = %q, want %q", gotHeaders.Get("X-Webot-Signature"), wantSig)
	}

	if resp.Reply != "找到3部短剧" {
		t.Errorf("Reply = %q, want 找到3部短剧", resp.Reply)
	}
	if !resp.Consume {
		t.Errorf("Consume = false, want default true when omitted in JSON")
	}
	if !resp.EnterSession || resp.Metadata["count"] != float64(3) {
		t.Errorf("unexpected response flags/metadata: %+v", resp)
	}
}

func TestHTTPExecutor_ConsumeFalseAndTruncation(t *testing.T) {
	longText := strings.Repeat("汉", 4500)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"reply":        longText,
			"consume":      false,
			"exit_session": true,
		})
	}))
	defer srv.Close()

	exec := NewHTTPExecutor()
	skill := EffectiveSkill{
		Skill: Skill{
			Type: SkillTypeHTTP,
			HTTPConfig: &HTTPConfig{
				URL:             srv.URL,
				AllowPrivateNet: true,
			},
		},
	}

	resp, err := exec.Execute(context.Background(), ExecuteRequest{}, skill)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if resp.Consume {
		t.Errorf("expected Consume=false")
	}
	if !resp.ExitSession {
		t.Errorf("expected ExitSession=true")
	}
	if utf8.RuneCountInString(resp.Reply) > MaxReplyRunes {
		t.Errorf("reply runes = %d, exceeds MaxReplyRunes %d", utf8.RuneCountInString(resp.Reply), MaxReplyRunes)
	}
	if !strings.HasSuffix(resp.Reply, replyTruncateMarker) {
		t.Errorf("expected reply to end with truncation marker")
	}
}

func TestHTTPExecutor_BlocksLoopbackWhenAllowPrivateNetFalse(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{"reply":"should not reach"}`))
	}))
	defer srv.Close()

	exec := NewHTTPExecutor()
	skill := EffectiveSkill{
		Skill: Skill{
			Type: SkillTypeHTTP,
			HTTPConfig: &HTTPConfig{
				URL:             srv.URL,
				AllowPrivateNet: false,
			},
		},
	}

	_, err := exec.Execute(context.Background(), ExecuteRequest{}, skill)
	if err == nil {
		t.Fatal("expected SSRF block error for loopback URL when allow_private_net=false")
	}
	if called {
		t.Fatal("loopback server must NOT have been reached when allow_private_net=false")
	}
}

func TestHTTPExecutor_TimeoutAndErrorSanitization(t *testing.T) {
	const secret = "leak-me-not-secret"

	t.Run("timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		exec := NewHTTPExecutor()
		skill := EffectiveSkill{
			Skill: Skill{
				Type: SkillTypeHTTP,
				HTTPConfig: &HTTPConfig{
					URL:             srv.URL + "/secret-path?token=abc",
					Secret:          secret,
					AllowPrivateNet: true,
					TimeoutSec:      1,
				},
			},
		}

		_, err := exec.Execute(ctx, ExecuteRequest{}, skill)
		if err == nil {
			t.Fatal("expected timeout error")
		}
		if !strings.Contains(err.Error(), "timed out") {
			t.Errorf("expected timeout error message, got: %v", err)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "secret-path") {
			t.Errorf("error leaked sensitive info: %v", err)
		}
	})

	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal stack trace: db password=xyz"))
		}))
		defer srv.Close()

		exec := NewHTTPExecutor()
		skill := EffectiveSkill{
			Skill: Skill{
				Type: SkillTypeHTTP,
				HTTPConfig: &HTTPConfig{
					URL:             srv.URL + "/internal",
					Secret:          secret,
					AllowPrivateNet: true,
				},
			},
		}

		_, err := exec.Execute(context.Background(), ExecuteRequest{}, skill)
		if err == nil {
			t.Fatal("expected error for 500 status")
		}
		if !strings.Contains(err.Error(), "status 500") {
			t.Errorf("expected status 500 error, got: %v", err)
		}
		if strings.Contains(err.Error(), "password") || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), srv.URL) {
			t.Errorf("error leaked sensitive data: %v", err)
		}
	})

	t.Run("oversized body rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"reply":"` + strings.Repeat("a", MaxHTTPResponseBytes+100) + `"}`))
		}))
		defer srv.Close()

		exec := NewHTTPExecutor()
		skill := EffectiveSkill{
			Skill: Skill{
				Type: SkillTypeHTTP,
				HTTPConfig: &HTTPConfig{
					URL:             srv.URL,
					AllowPrivateNet: true,
				},
			},
		}

		_, err := exec.Execute(context.Background(), ExecuteRequest{}, skill)
		if err == nil {
			t.Fatal("expected error for oversized response body")
		}
		if !strings.Contains(err.Error(), "exceeds") {
			t.Errorf("expected size limit error, got: %v", err)
		}
	})

	t.Run("redirect not followed", func(t *testing.T) {
		redirected := false
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirected = true
			_, _ = w.Write([]byte(`{"reply":"redirected"}`))
		}))
		defer target.Close()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		defer srv.Close()

		exec := NewHTTPExecutor()
		skill := EffectiveSkill{
			Skill: Skill{
				Type: SkillTypeHTTP,
				HTTPConfig: &HTTPConfig{
					URL:             srv.URL,
					Secret:          secret,
					AllowPrivateNet: true,
				},
			},
		}

		_, err := exec.Execute(context.Background(), ExecuteRequest{}, skill)
		if err == nil {
			t.Fatal("expected error on 302 redirect")
		}
		if !strings.Contains(err.Error(), "status 302") {
			t.Errorf("expected status 302 error, got: %v", err)
		}
		if redirected {
			t.Fatal("redirect must NOT be followed")
		}
	})
}

func TestTemplateExecutor_VariableSubstitution(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	exp := time.Date(2026, 12, 31, 23, 59, 0, 0, loc).Unix()

	exec := NewTemplateExecutor(loc)
	skill := EffectiveSkill{
		Skill: Skill{
			Type: SkillTypeTemplate,
			TemplateConfig: &TemplateConfig{
				Body: "触发={{trigger}} 查询={{query}} 套餐={{plan}} 积分={{points}} 到期={{vip_expires_at}} 用户={{sender_id}}",
			},
		},
	}

	resp, err := exec.Execute(context.Background(), ExecuteRequest{
		Trigger: "客服",
		Query:   "联系人工",
		User: ExecuteUser{
			SenderID:     "wx_123",
			Plan:         PlanVIP,
			IsVIP:        true,
			Points:       88,
			VIPExpiresAt: exp,
		},
	}, skill)
	if err != nil {
		t.Fatalf("TemplateExecutor failed: %v", err)
	}
	want := "触发=客服 查询=联系人工 套餐=vip 积分=88 到期=2026-12-31 23:59 用户=wx_123"
	if resp.Reply != want {
		t.Errorf("Reply = %q, want %q", resp.Reply, want)
	}
	if !resp.Consume {
		t.Errorf("expected TemplateExecutor to return Consume=true")
	}
}
