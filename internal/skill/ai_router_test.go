package skill

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func makeOpenAIJSONResponse(statusCode int, model, content string) *http.Response {
	payload := map[string]any{
		"model": model,
		"choices": []map[string]any{
			{
				"message": map[string]any{
					"role":    "assistant",
					"content": content,
				},
			},
		},
	}
	b, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: statusCode,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(b)),
	}
}

func newTestOpenAIRouter(cfg RouterConfig, rt roundTripFunc) *OpenAIRouter {
	return &OpenAIRouter{
		ConfigProvider: func() RouterConfig { return cfg },
		HTTPClient: &http.Client{
			Transport: rt,
		},
	}
}

func TestAIRouter_NaturalLanguageCallSkill_BillingAndQuotaEnforcement(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()

	nextConsume := false
	var execQueries []string
	builtins.RegisterFunc("drama", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		execQueries = append(execQueries, req.Query)
		return ExecuteResponse{
			Reply:   "找到短剧：" + req.Query,
			Consume: nextConsume,
		}, nil
	})

	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:             "s-drama",
				Slug:           "drama",
				Name:           "短剧搜索",
				Category:       "资源搜索",
				Description:    "搜索热门短剧资源",
				UsageHint:      "请发送：短剧 剧名",
				Type:           SkillTypeBuiltin,
				AccessLevel:    AccessAll,
				DailyFreeLimit: 1,
				CostPoints:     0,
				DenyReply:      "今日免费次数已用完，请开通 VIP",
				ShowInMenu:     true,
				Enabled:        true,
				SortOrder:      1,
				Triggers:       []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
			},
		},
	}

	var capturedReq openAIChatRequest
	var capturedAuth, capturedURL string
	routerCalls := 0
	aiRouter := newTestOpenAIRouter(RouterConfig{
		Enabled:   true,
		BaseURL:   "https://router.example.test/v1/",
		APIKey:    "sk-test-secret",
		Model:     "qwen-turbo",
		TimeoutMs: 4000,
	}, func(req *http.Request) (*http.Response, error) {
		routerCalls++
		capturedURL = req.URL.String()
		capturedAuth = req.Header.Get("Authorization")
		body, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(body, &capturedReq)

		// Return markdown fenced JSON on the first call to verify graceful fence parsing.
		content := "```json\n{\"action\":\"call_skill\",\"skill_slug\":\"drama\",\"query\":\"斗破苍穹\",\"confidence\":0.96}\n```"
		return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", content), nil
	})

	var samples []*RouterSample
	eng := NewEngine(
		repo,
		builtins,
		WithAIRouter(aiRouter),
		WithSampleRecorder(func(_ context.Context, s *RouterSample) {
			samples = append(samples, s)
		}),
	)

	bot := BotConfig{
		BotID:        "bot-1",
		FallbackMode: FallbackAIRouter,
	}

	// Call 1: consume=false -> succeeds without consuming daily free quota.
	nextConsume = false
	res, err := eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "user-1",
		Content:  "帮我找一下斗破苍穹这部短剧",
	})
	if err != nil {
		t.Fatalf("HandleMessage call 1 error: %v", err)
	}
	if !res.Handled || res.Kind != ResultKindSkill || res.SkillSlug != "drama" || res.Consumed {
		t.Fatalf("unexpected call 1 result: %+v", res)
	}
	if res.RouteSource != RouteSourceAIRouter || res.Confidence != 0.96 {
		t.Fatalf("expected ai_router route source & confidence 0.96, got %+v", res)
	}
	if capturedURL != "https://router.example.test/v1/chat/completions" {
		t.Errorf("unexpected endpoint URL: %s", capturedURL)
	}
	if capturedAuth != "Bearer sk-test-secret" {
		t.Errorf("unexpected Authorization header: %s", capturedAuth)
	}
	if capturedReq.Temperature != 0.1 || capturedReq.MaxTokens != 300 || capturedReq.ResponseFormat == nil || capturedReq.ResponseFormat.Type != "json_object" {
		t.Errorf("unexpected OpenAI request params: %+v", capturedReq)
	}
	if len(samples) != 1 || samples[0].ExecutionStatus != UsageStatusNoCharge || samples[0].RouteSource != RouteSourceAIRouter {
		t.Fatalf("expected no_charge ai_router sample, got %+v", samples)
	}

	// Call 2: consume=true -> uses the 1/1 daily free quota.
	nextConsume = true
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "user-1",
		Content:  "再查一下斗破苍穹",
	})
	if err != nil {
		t.Fatalf("HandleMessage call 2 error: %v", err)
	}
	if res.Kind != ResultKindSkill || !res.Consumed || res.BilledType != BilledFree {
		t.Fatalf("expected billed free call, got %+v", res)
	}
	if len(samples) != 2 || samples[1].ExecutionStatus != UsageStatusOK {
		t.Fatalf("expected ok sample on call 2, got %+v", samples[1])
	}

	// Call 3: daily free limit exhausted -> MUST be denied even via AI router!
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "user-1",
		Content:  "还想看斗破苍穹",
	})
	if err != nil {
		t.Fatalf("HandleMessage call 3 error: %v", err)
	}
	if res.Kind != ResultKindDenied || res.Reply != "今日免费次数已用完，请开通 VIP" || res.Consumed {
		t.Fatalf("expected quota denial on call 3, got %+v", res)
	}
	if len(execQueries) != 2 {
		t.Errorf("executor should have been called only twice (not on denied call 3), got %d", len(execQueries))
	}
	if len(samples) != 3 || samples[2].ExecutionStatus != UsageStatusDenied {
		t.Fatalf("expected denied sample on call 3, got %+v", samples[2])
	}
	if routerCalls != 3 {
		t.Errorf("expected 3 router calls, got %d", routerCalls)
	}
}

func TestAIRouter_MultiTurnSlotFilling(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()

	var receivedQuery string
	builtins.RegisterFunc("drama", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		receivedQuery = req.Query
		return ExecuteResponse{Reply: "已为您找到《" + req.Query + "》全集", Consume: true}, nil
	})

	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-drama",
				Slug:        "drama",
				Name:        "短剧搜索",
				Description: "按剧名搜索短剧资源",
				UsageHint:   "请告诉我您想搜索的剧名",
				Type:        SkillTypeBuiltin,
				AccessLevel: AccessAll,
				Enabled:     true,
				ShowInMenu:  true,
			},
		},
	}

	turn := 0
	var turn2Messages []openAIChatMessage
	aiRouter := newTestOpenAIRouter(RouterConfig{
		Enabled: true,
		BaseURL: "https://router.example.test/v1",
		Model:   "qwen-mini",
	}, func(req *http.Request) (*http.Response, error) {
		turn++
		var payload openAIChatRequest
		body, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(body, &payload)

		if turn == 1 {
			// Turn 1: no history yet -> ask to clarify.
			if len(payload.Messages) != 2 {
				t.Errorf("turn 1 expected 2 messages (system+user), got %d", len(payload.Messages))
			}
			return makeOpenAIJSONResponse(http.StatusOK, "qwen-mini",
				`{"action":"clarify","skill_slug":"drama","reply":"请问您想搜索哪部短剧的名称？","confidence":0.91}`), nil
		}

		// Turn 2: history from Turn 1 must be passed!
		turn2Messages = payload.Messages
		return makeOpenAIJSONResponse(http.StatusOK, "qwen-mini",
			`{"action":"call_skill","skill_slug":"drama","query":"斗破苍穹","confidence":0.98}`), nil
	})

	var samples []*RouterSample
	eng := NewEngine(
		repo,
		builtins,
		WithAIRouter(aiRouter),
		WithSampleRecorder(func(_ context.Context, s *RouterSample) {
			samples = append(samples, s)
		}),
	)

	bot := BotConfig{BotID: "bot-1", FallbackMode: FallbackAIRouter}

	// Turn 1: vague query -> clarify.
	res1, err := eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "u-slot",
		Content:  "我想查个东西",
	})
	if err != nil {
		t.Fatalf("turn 1 error: %v", err)
	}
	if res1.Kind != ResultKindClarify || res1.Reply != "请问您想搜索哪部短剧的名称？" || res1.RouteSource != RouteSourceAIRouter {
		t.Fatalf("unexpected turn 1 result: %+v", res1)
	}
	if len(samples) != 1 || samples[0].ExecutionStatus != SampleStatusClarify || samples[0].ContextJSON != "[]" {
		t.Fatalf("unexpected turn 1 sample: %+v", samples[0])
	}

	// Turn 2: user completes slot with "斗破苍穹" -> routes to drama with Turn 1 history!
	res2, err := eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "u-slot",
		Content:  "斗破苍穹",
	})
	if err != nil {
		t.Fatalf("turn 2 error: %v", err)
	}
	if res2.Kind != ResultKindSkill || res2.SkillSlug != "drama" || receivedQuery != "斗破苍穹" {
		t.Fatalf("unexpected turn 2 result: res=%+v query=%q", res2, receivedQuery)
	}
	// Verify Turn 2 received system + Turn1(user) + Turn1(assistant) + Turn2(user).
	if len(turn2Messages) != 4 {
		t.Fatalf("turn 2 expected 4 messages (system + 2 history + user), got %d: %+v", len(turn2Messages), turn2Messages)
	}
	if turn2Messages[1].Role != "user" || turn2Messages[1].Content != "我想查个东西" ||
		turn2Messages[2].Role != "assistant" || turn2Messages[2].Content != "请问您想搜索哪部短剧的名称？" ||
		turn2Messages[3].Role != "user" || turn2Messages[3].Content != "斗破苍穹" {
		t.Errorf("unexpected turn 2 message sequence: %+v", turn2Messages)
	}

	// Verify Turn 2 sample captured Turn 1 history in ContextJSON.
	if len(samples) != 2 || samples[1].ExecutionStatus != UsageStatusOK {
		t.Fatalf("unexpected turn 2 sample: %+v", samples[1])
	}
	var recordedHistory []ChatTurn
	if err := json.Unmarshal([]byte(samples[1].ContextJSON), &recordedHistory); err != nil {
		t.Fatalf("unmarshal ContextJSON: %v", err)
	}
	if len(recordedHistory) != 2 || recordedHistory[0].Content != "我想查个东西" {
		t.Errorf("unexpected recorded history: %+v", recordedHistory)
	}
}

func TestAIRouter_OwnerAIControlNaturalLanguage_AndStrictNonOwnerIsolation(t *testing.T) {
	repo := newMemRepo()
	builtins := NewBuiltinRegistry()

	var controlCalls []string
	builtins.RegisterFunc("ai-control", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		controlCalls = append(controlCalls, req.Query)
		return ExecuteResponse{Reply: "电脑执行：" + req.Query, Consume: true}, nil
	})
	builtins.RegisterFunc("drama", func(_ context.Context, req ExecuteRequest, _ EffectiveSkill) (ExecuteResponse, error) {
		return ExecuteResponse{Reply: "短剧：" + req.Query, Consume: true}, nil
	})

	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-control",
				Slug:        "ai-control",
				Name:        "电脑远程控制",
				Category:    "远程办公",
				Description: "查看、连接、退出并自然语言操作主人已绑定的电脑和本地项目",
				Type:        SkillTypeBuiltin,
				AccessLevel: AccessOwner,
				Enabled:     true,
				ShowInMenu:  true,
				SortOrder:   0,
			},
		},
		{
			Skill: Skill{
				ID:          "s-drama",
				Slug:        "drama",
				Name:        "短剧搜索",
				Type:        SkillTypeBuiltin,
				AccessLevel: AccessAll,
				Enabled:     true,
				ShowInMenu:  true,
				SortOrder:   1,
			},
		},
	}

	var lastSystemPrompt string
	var nextDecision string
	aiRouter := newTestOpenAIRouter(RouterConfig{
		Enabled: true,
		BaseURL: "https://router.example.test/v1",
		Model:   "qwen-turbo",
	}, func(req *http.Request) (*http.Response, error) {
		var payload openAIChatRequest
		body, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(body, &payload)
		if len(payload.Messages) > 0 {
			lastSystemPrompt = payload.Messages[0].Content
		}
		return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", nextDecision), nil
	})

	var samples []*RouterSample
	eng := NewEngine(
		repo,
		builtins,
		WithAIRouter(aiRouter),
		WithSampleRecorder(func(_ context.Context, s *RouterSample) {
			samples = append(samples, s)
		}),
	)

	bot := BotConfig{
		BotID:         "bot-1",
		OwnerSenderID: "owner-wx",
		FallbackMode:  FallbackAIRouter,
		FallbackReply: "抱歉没听懂，请发菜单看看。",
	}

	// 1. Non-owner sends computer control request -> ai-control MUST NOT appear in system prompt or AvailableSkills!
	// Even if router hallucinates call_skill ai-control, engine MUST block it and return FallbackReply!
	nextDecision = `{"action":"call_skill","skill_slug":"ai-control","query":"看看我绑定的电脑","confidence":0.95}`
	res, err := eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "stranger-1",
		Content:  "看看我绑定的电脑",
	})
	if err != nil {
		t.Fatalf("non-owner error: %v", err)
	}
	if res.Kind != ResultKindFallback || res.Reply != "抱歉没听懂，请发菜单看看。" || res.RouteSource != RouteSourceFallback {
		t.Fatalf("expected fallback for hallucinated owner skill, got %+v", res)
	}
	if len(controlCalls) != 0 {
		t.Fatalf("ai-control MUST NOT be executed for non-owner, calls=%v", controlCalls)
	}
	if strings.Contains(lastSystemPrompt, "ai-control") || strings.Contains(lastSystemPrompt, "电脑远程控制") {
		t.Errorf("owner-only skill leaked into non-owner router prompt:\n%s", lastSystemPrompt)
	}
	if len(samples) != 1 || samples[0].ExecutionStatus != UsageStatusError || strings.Contains(samples[0].AvailableSkillsJSON, "ai-control") || strings.Contains(samples[0].PredictedJSON, "ai-control") {
		t.Errorf("owner-only skill leaked into non-owner sample: %+v", samples[0])
	}

	// 2. Owner sends natural language requests -> ai-control IS included in prompt and executes cleanly!
	ownerPrompts := []string{
		"看看我绑定的电脑",
		"帮我操作电脑查一下项目报错",
		"退出电脑控制",
	}
	for _, msgText := range ownerPrompts {
		decisionBytes, _ := json.Marshal(map[string]any{
			"action":     "call_skill",
			"skill_slug": "ai-control",
			"query":      msgText,
			"confidence": 0.97,
		})
		nextDecision = string(decisionBytes)

		res, err = eng.HandleMessage(context.Background(), InboundMessage{
			Bot:      bot,
			SenderID: "owner-wx",
			Content:  msgText,
		})
		if err != nil {
			t.Fatalf("owner HandleMessage(%q) error: %v", msgText, err)
		}
		if res.Kind != ResultKindSkill || res.SkillSlug != "ai-control" || res.BilledType != BilledOwner || res.Reply != "电脑执行："+msgText {
			t.Fatalf("unexpected owner ai-control result for %q: %+v", msgText, res)
		}
		if !strings.Contains(lastSystemPrompt, "ai-control") || !strings.Contains(lastSystemPrompt, "电脑控制路由规则") {
			t.Errorf("expected ai-control and computer control guidance in owner system prompt:\n%s", lastSystemPrompt)
		}
	}
	if len(controlCalls) != len(ownerPrompts) {
		t.Fatalf("expected %d ai-control calls, got %d", len(ownerPrompts), len(controlCalls))
	}
}

func TestAIRouter_NaturalLanguageRedeemAccountMenuAndChat(t *testing.T) {
	repo := newMemRepo()
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 24, 9, 0, 0, 0, loc)

	repo.codes["VIP-1234"] = &RedemptionCode{
		Code:    "VIP-1234",
		Type:    CodeTypeVIPDays,
		Value:   30,
		MaxUses: 5,
	}
	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-drama",
				Slug:        "drama",
				Name:        "短剧搜索",
				Type:        SkillTypeTemplate,
				AccessLevel: AccessAll,
				Enabled:     true,
				ShowInMenu:  true,
				TemplateConfig: &TemplateConfig{
					Body: "ok",
				},
			},
		},
	}

	var nextDecision string
	aiRouter := newTestOpenAIRouter(RouterConfig{
		Enabled: true,
		BaseURL: "https://router.example.test/v1",
		Model:   "qwen-turbo",
	}, func(_ *http.Request) (*http.Response, error) {
		return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", nextDecision), nil
	})

	var samples []*RouterSample
	eng := NewEngine(
		repo,
		nil,
		WithClock(func() time.Time { return now }),
		WithLocation(loc),
		WithAIRouter(aiRouter),
		WithSampleRecorder(func(_ context.Context, s *RouterSample) {
			samples = append(samples, s)
		}),
	)

	bot := BotConfig{BotID: "bot-1", FallbackMode: FallbackAIRouter}

	// 1. Natural language redeem with code.
	nextDecision = `{"action":"redeem","code":"VIP-1234","confidence":0.99}`
	res, err := eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "u1",
		Content:  "帮我兑一下 VIP-1234",
	})
	if err != nil {
		t.Fatalf("redeem error: %v", err)
	}
	if res.Kind != ResultKindSystemRedeem || res.RouteSource != RouteSourceAIRouter || !strings.Contains(res.Reply, "30 天") {
		t.Fatalf("unexpected redeem result: %+v", res)
	}

	// 2. Natural language account check after VIP redemption.
	nextDecision = `{"action":"show_account","confidence":0.95}`
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "u1",
		Content:  "我会员啥时候到期",
	})
	if err != nil {
		t.Fatalf("show_account error: %v", err)
	}
	if res.Kind != ResultKindSystemAccount || res.RouteSource != RouteSourceAIRouter || !strings.Contains(res.Reply, "VIP 会员") || !strings.Contains(res.Reply, "2026-12-24") {
		t.Fatalf("unexpected account result: %+v", res)
	}

	// 3. Natural language show_menu with empty reply -> renders dynamic menu.
	nextDecision = `{"action":"show_menu","confidence":0.94}`
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "u1",
		Content:  "你都能干嘛呀",
	})
	if err != nil {
		t.Fatalf("show_menu error: %v", err)
	}
	if res.Kind != ResultKindSystemMenu || !strings.Contains(res.Reply, "短剧搜索") {
		t.Fatalf("unexpected menu result: %+v", res)
	}

	// 4. Natural language chat.
	nextDecision = `{"action":"chat","reply":"你好呀！我可以帮你搜短剧或查账户信息。","confidence":0.88}`
	res, err = eng.HandleMessage(context.Background(), InboundMessage{
		Bot:      bot,
		SenderID: "u1",
		Content:  "早上好",
	})
	if err != nil {
		t.Fatalf("chat error: %v", err)
	}
	if res.Kind != ResultKindAIChat || res.Reply != "你好呀！我可以帮你搜短剧或查账户信息。" {
		t.Fatalf("unexpected chat result: %+v", res)
	}

	if len(samples) != 4 {
		t.Fatalf("expected 4 recorded samples, got %d", len(samples))
	}
	if samples[0].ExecutionStatus != SampleStatusSystem ||
		samples[1].ExecutionStatus != SampleStatusSystem ||
		samples[2].ExecutionStatus != SampleStatusSystem ||
		samples[3].ExecutionStatus != SampleStatusChat {
		t.Errorf("unexpected sample statuses: %+v %+v %+v %+v", samples[0], samples[1], samples[2], samples[3])
	}
}

func TestAIRouter_FastPathBypassesRouterAndRecordsSampleSafely(t *testing.T) {
	repo := newMemRepo()
	repo.skills["bot-1"] = []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-drama",
				Slug:        "drama",
				Name:        "短剧搜索",
				Type:        SkillTypeTemplate,
				AccessLevel: AccessAll,
				Enabled:     true,
				ShowInMenu:  true,
				Triggers:    []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
				TemplateConfig: &TemplateConfig{
					Body: "快路径搜索：{{query}}",
				},
			},
		},
	}

	var routerCalls atomic.Int32
	aiRouter := newTestOpenAIRouter(RouterConfig{
		Enabled: true,
		BaseURL: "https://router.example.test/v1",
		Model:   "qwen-turbo",
	}, func(_ *http.Request) (*http.Response, error) {
		routerCalls.Add(1)
		return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", `{"action":"chat","reply":"should not be called"}`), nil
	})

	var samples []*RouterSample
	eng := NewEngine(
		repo,
		nil,
		WithAIRouter(aiRouter),
		WithSampleRecorder(func(_ context.Context, s *RouterSample) {
			samples = append(samples, s)
		}),
	)

	bot := BotConfig{BotID: "bot-1", FallbackMode: FallbackAIRouter}

	// 1. Exact system command "菜单" -> fast path, 0 router calls.
	res, err := eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "菜单"})
	if err != nil || res.Kind != ResultKindSystemMenu || res.RouteSource != RouteSourceFastPath {
		t.Fatalf("expected fast_path menu, got res=%+v err=%v", res, err)
	}

	// 2. Deterministic skill trigger "短剧 庆余年" -> fast path, 0 router calls.
	res, err = eng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "短剧 庆余年"})
	if err != nil || res.Kind != ResultKindSkill || res.Reply != "快路径搜索：庆余年" || res.RouteSource != RouteSourceFastPath {
		t.Fatalf("expected fast_path skill, got res=%+v err=%v", res, err)
	}

	if routerCalls.Load() != 0 {
		t.Fatalf("fast path should make 0 AI router calls, got %d", routerCalls.Load())
	}
	if len(samples) != 2 {
		t.Fatalf("expected 2 fast_path samples, got %d", len(samples))
	}
	if samples[0].RouteSource != RouteSourceFastPath || samples[0].PredictedAction != RouteActionShowMenu {
		t.Errorf("unexpected sample[0]: %+v", samples[0])
	}
	if samples[1].RouteSource != RouteSourceFastPath || samples[1].PredictedAction != RouteActionCallSkill || samples[1].PredictedSkillSlug != "drama" || samples[1].PredictedQuery != "庆余年" {
		t.Errorf("unexpected sample[1]: %+v", samples[1])
	}

	// 3. A panicking SampleRecorder MUST NOT fail or panic HandleMessage.
	panicEng := NewEngine(
		repo,
		nil,
		WithSampleRecorder(func(_ context.Context, _ *RouterSample) {
			panic("simulated recorder failure")
		}),
	)
	res, err = panicEng.HandleMessage(context.Background(), InboundMessage{Bot: bot, SenderID: "u1", Content: "菜单"})
	if err != nil || !res.Handled || res.Kind != ResultKindSystemMenu {
		t.Fatalf("panicking sample recorder should not affect reply: res=%+v err=%v", res, err)
	}
}

func TestAIRouter_TimeoutMalformedJSONAndErrorDegradation(t *testing.T) {
	repo := newMemRepo()
	bot := BotConfig{
		BotID:         "bot-1",
		FallbackMode:  FallbackAIRouter,
		FallbackReply: "当前繁忙，请发送「菜单」重试。",
	}

	cases := []struct {
		name string
		rt   roundTripFunc
	}{
		{
			name: "timeout",
			rt: func(req *http.Request) (*http.Response, error) {
				return nil, context.DeadlineExceeded
			},
		},
		{
			name: "malformed_json",
			rt: func(req *http.Request) (*http.Response, error) {
				return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", `{"action":"call_skill", broken`), nil
			},
		},
		{
			name: "plain_non_json_text",
			rt: func(req *http.Request) (*http.Response, error) {
				return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", `抱歉我无法输出 JSON`), nil
			},
		},
		{
			name: "unknown_action",
			rt: func(req *http.Request) (*http.Response, error) {
				return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", `{"action":"drop_database","confidence":0.99}`), nil
			},
		},
		{
			name: "http_500",
			rt: func(req *http.Request) (*http.Response, error) {
				return makeOpenAIJSONResponse(http.StatusInternalServerError, "qwen-turbo", `{}`), nil
			},
		},
		{
			name: "oversized_response_over_256kib",
			rt: func(req *http.Request) (*http.Response, error) {
				huge := bytes.Repeat([]byte("a"), MaxRouterResponseBytes+128)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewReader(huge)),
				}, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aiRouter := newTestOpenAIRouter(RouterConfig{
				Enabled:   true,
				BaseURL:   "https://router.example.test/v1",
				Model:     "qwen-turbo",
				TimeoutMs: 500, // also exercises min clamp to 1000ms
			}, tc.rt)

			var samples []*RouterSample
			eng := NewEngine(
				repo,
				nil,
				WithAIRouter(aiRouter),
				WithSampleRecorder(func(_ context.Context, s *RouterSample) {
					samples = append(samples, s)
				}),
			)

			res, err := eng.HandleMessage(context.Background(), InboundMessage{
				Bot:      bot,
				SenderID: "u-err",
				Content:  "随便问一句",
			})
			if err != nil {
				t.Fatalf("expected graceful degradation without error, got err=%v", err)
			}
			if !res.Handled || res.Kind != ResultKindFallback || res.Reply != bot.FallbackReply || res.RouteSource != RouteSourceFallback {
				t.Fatalf("expected fallback reply, got %+v", res)
			}
			if len(samples) != 1 || samples[0].RouteSource != RouteSourceFallback || samples[0].ExecutionStatus != UsageStatusError {
				t.Fatalf("expected fallback error sample, got %+v", samples)
			}
		})
	}

	// Verify timeout clamping helper bounds.
	if got := clampRouterTimeoutMs(0); got != DefaultRouterTimeoutMs {
		t.Errorf("clamp(0) = %d, want %d", got, DefaultRouterTimeoutMs)
	}
	if got := clampRouterTimeoutMs(200); got != MinRouterTimeoutMs {
		t.Errorf("clamp(200) = %d, want %d", got, MinRouterTimeoutMs)
	}
	if got := clampRouterTimeoutMs(99999); got != MaxRouterTimeoutMs {
		t.Errorf("clamp(99999) = %d, want %d", got, MaxRouterTimeoutMs)
	}
	if got := clampRouterTimeoutMs(3500); got != 3500 {
		t.Errorf("clamp(3500) = %d, want 3500", got)
	}
}

func TestFormatTrainingJSONLLine_MatchesBuildRouterSystemPromptAndZeroPII(t *testing.T) {
	skills := []SkillSummary{
		{
			Slug:        "drama",
			Name:        "短剧搜索",
			Category:    "资源",
			Description: "搜索短剧资源",
			UsageHint:   "短剧 剧名",
			AccessLevel: AccessAll,
			Triggers:    []string{"短剧"},
		},
	}
	sysPrompt := BuildRouterSystemPrompt(skills, "优先匹配短剧搜索")
	history := []ChatTurn{
		{Role: "user", Content: "我想搜部剧"},
		{Role: "assistant", Content: "请问您想搜索哪部短剧？"},
	}
	decision := RouteDecision{
		Action:     RouteActionCallSkill,
		SkillSlug:  "drama",
		Query:      "斗破苍穹",
		Confidence: 0.97,
		Model:      "qwen-turbo",
		LatencyMs:  123,
	}

	line, err := FormatTrainingJSONLLine(sysPrompt, history, "斗破苍穹", CanonicalDecisionJSON(decision))
	if err != nil {
		t.Fatalf("FormatTrainingJSONLLine error: %v", err)
	}
	if bytes.Contains(line, []byte("\n")) {
		t.Fatalf("JSONL line must not contain raw newlines: %s", string(line))
	}

	var parsed struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(line, &parsed); err != nil {
		t.Fatalf("JSONL line is not valid JSON: %v", err)
	}
	if len(parsed.Messages) != 5 {
		t.Fatalf("expected 5 messages (system + 2 history + user + assistant), got %d", len(parsed.Messages))
	}
	if parsed.Messages[0].Role != "system" || parsed.Messages[0].Content != sysPrompt {
		t.Errorf("system prompt mismatch")
	}
	if parsed.Messages[1].Role != "user" || parsed.Messages[1].Content != "我想搜部剧" {
		t.Errorf("history[0] mismatch: %+v", parsed.Messages[1])
	}
	if parsed.Messages[2].Role != "assistant" || parsed.Messages[2].Content != "请问您想搜索哪部短剧？" {
		t.Errorf("history[1] mismatch: %+v", parsed.Messages[2])
	}
	if parsed.Messages[3].Role != "user" || parsed.Messages[3].Content != "斗破苍穹" {
		t.Errorf("user message mismatch: %+v", parsed.Messages[3])
	}
	if parsed.Messages[4].Role != "assistant" {
		t.Errorf("expected assistant role on last message, got %q", parsed.Messages[4].Role)
	}

	// Assistant content must be valid compact JSON without runtime metadata (model/latency_ms) or PII.
	var assistantObj map[string]any
	if err := json.Unmarshal([]byte(parsed.Messages[4].Content), &assistantObj); err != nil {
		t.Fatalf("assistant content is not valid JSON: %v", err)
	}
	if assistantObj["action"] != RouteActionCallSkill || assistantObj["skill_slug"] != "drama" || assistantObj["query"] != "斗破苍穹" {
		t.Errorf("unexpected assistant JSON payload: %+v", assistantObj)
	}
	if _, hasModel := assistantObj["model"]; hasModel {
		t.Errorf("runtime field 'model' must not appear in canonical training JSON")
	}
	if _, hasLatency := assistantObj["latency_ms"]; hasLatency {
		t.Errorf("runtime field 'latency_ms' must not appear in canonical training JSON")
	}

	// Reject invalid assistant JSON.
	if _, err := FormatTrainingJSONLLine(sysPrompt, nil, "hi", "{invalid"); err == nil {
		t.Errorf("expected error for invalid assistantJSON")
	}
}

func TestEngine_SimulateRoute_FastPathAndAIRouter(t *testing.T) {
	repo := newMemRepo()
	skills := []EffectiveSkill{
		{
			Skill: Skill{
				ID:          "s-control",
				Slug:        "ai-control",
				Name:        "电脑远程控制",
				Type:        SkillTypeBuiltin,
				AccessLevel: AccessOwner,
				Enabled:     true,
				ShowInMenu:  true,
			},
		},
		{
			Skill: Skill{
				ID:          "s-drama",
				Slug:        "drama",
				Name:        "短剧搜索",
				Type:        SkillTypeTemplate,
				AccessLevel: AccessAll,
				Enabled:     true,
				ShowInMenu:  true,
				Triggers:    []TriggerRule{{Type: TriggerPrefix, Value: "短剧"}},
			},
		},
	}

	var nextDecision string
	var lastPrompt string
	routerCalls := 0
	aiRouter := newTestOpenAIRouter(RouterConfig{
		Enabled: true,
		BaseURL: "https://router.example.test/v1",
		Model:   "qwen-turbo",
	}, func(req *http.Request) (*http.Response, error) {
		routerCalls++
		var payload openAIChatRequest
		body, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(body, &payload)
		if len(payload.Messages) > 0 {
			lastPrompt = payload.Messages[0].Content
		}
		return makeOpenAIJSONResponse(http.StatusOK, "qwen-turbo", nextDecision), nil
	})

	eng := NewEngine(repo, nil, WithAIRouter(aiRouter))
	botCfg := BotConfig{BotID: "bot-1", OwnerSenderID: "owner-wx", FallbackMode: FallbackAIRouter}

	// 1. Fast path: system command.
	dec, src, err := eng.SimulateRoute(context.Background(), botCfg, skills, ExecuteUser{SenderID: "u1"}, "菜单")
	if err != nil || src != RouteSourceFastPath || dec.Action != RouteActionShowMenu || routerCalls != 0 {
		t.Fatalf("unexpected fast_path menu simulation: dec=%+v src=%q err=%v calls=%d", dec, src, err, routerCalls)
	}

	// 2. Fast path: prefix skill trigger.
	dec, src, err = eng.SimulateRoute(context.Background(), botCfg, skills, ExecuteUser{SenderID: "u1"}, "短剧 庆余年")
	if err != nil || src != RouteSourceFastPath || dec.Action != RouteActionCallSkill || dec.SkillSlug != "drama" || dec.Query != "庆余年" || routerCalls != 0 {
		t.Fatalf("unexpected fast_path skill simulation: dec=%+v src=%q err=%v calls=%d", dec, src, err, routerCalls)
	}

	// 3. AI router: natural language for normal user.
	nextDecision = `{"action":"call_skill","skill_slug":"drama","query":"庆余年","confidence":0.94}`
	dec, src, err = eng.SimulateRoute(context.Background(), botCfg, skills, ExecuteUser{SenderID: "u1"}, "帮我搜一下庆余年")
	if err != nil || src != RouteSourceAIRouter || dec.Action != RouteActionCallSkill || dec.SkillSlug != "drama" || dec.Query != "庆余年" {
		t.Fatalf("unexpected ai_router simulation: dec=%+v src=%q err=%v", dec, src, err)
	}
	if strings.Contains(lastPrompt, "ai-control") {
		t.Errorf("ai-control leaked in non-owner simulation prompt")
	}

	// 4. AI router: owner natural language -> routes to ai-control cleanly.
	nextDecision = `{"action":"call_skill","skill_slug":"ai-control","query":"连一下我的 Mac","confidence":0.97}`
	dec, src, err = eng.SimulateRoute(context.Background(), botCfg, skills, ExecuteUser{SenderID: "owner-wx", IsOwner: true}, "连一下我的 Mac")
	if err != nil || src != RouteSourceAIRouter || dec.Action != RouteActionCallSkill || dec.SkillSlug != "ai-control" {
		t.Fatalf("unexpected owner ai-control simulation: dec=%+v src=%q err=%v", dec, src, err)
	}
	if !strings.Contains(lastPrompt, "ai-control") {
		t.Errorf("expected ai-control in owner simulation prompt")
	}

	// 5. Non-owner hallucinated owner-only skill -> rejected with error.
	nextDecision = `{"action":"call_skill","skill_slug":"ai-control","query":"偷看电脑","confidence":0.9}`
	_, _, err = eng.SimulateRoute(context.Background(), botCfg, skills, ExecuteUser{SenderID: "u1"}, "偷看电脑")
	if err == nil {
		t.Fatalf("expected error when non-owner simulation routes to owner-only skill")
	}

	// Verify SimulateRoute did not mutate repository.
	if len(repo.customers) != 0 || len(repo.logs) != 0 {
		t.Errorf("SimulateRoute mutated repo: customers=%d logs=%d", len(repo.customers), len(repo.logs))
	}
}

func TestConversationMemory_BoundedLRUTTLAndConcurrency(t *testing.T) {
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	mem := NewConversationMemory(2, 4, 10*time.Minute, clock)

	// Keeps only last 4 turns.
	for i := 1; i <= 3; i++ {
		mem.Append("bot:u1",
			ChatTurn{Role: "user", Content: "u" + string(rune('0'+i))},
			ChatTurn{Role: "assistant", Content: "a" + string(rune('0'+i))},
		)
	}
	turns := mem.Get("bot:u1")
	if len(turns) != 4 || turns[0].Content != "u2" || turns[3].Content != "a3" {
		t.Fatalf("expected last 4 turns [u2 a2 u3 a3], got %+v", turns)
	}

	// LRU capacity eviction (maxSessions = 2).
	mem.Append("bot:u2", ChatTurn{Role: "user", Content: "hi2"})
	_ = mem.Get("bot:u1") // touch u1 so u2 becomes LRU
	mem.Append("bot:u3", ChatTurn{Role: "user", Content: "hi3"})
	if mem.Len() != 2 {
		t.Fatalf("expected 2 sessions, got %d", mem.Len())
	}
	if mem.Get("bot:u2") != nil {
		t.Errorf("expected u2 to be evicted by LRU")
	}
	if mem.Get("bot:u1") == nil || mem.Get("bot:u3") == nil {
		t.Errorf("expected u1 and u3 to remain in memory")
	}

	// TTL expiration after >10 minutes.
	clockMu.Lock()
	now = now.Add(11 * time.Minute)
	clockMu.Unlock()
	if got := mem.Get("bot:u1"); got != nil {
		t.Errorf("expected u1 to expire after TTL, got %+v", got)
	}

	// Concurrent safety check under -race.
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := memoryKey("bot", string(rune('a'+id%4)))
			for j := 0; j < 20; j++ {
				mem.Append(key, ChatTurn{Role: "user", Content: "ping"}, ChatTurn{Role: "assistant", Content: "pong"})
				_ = mem.Get(key)
			}
		}(g)
	}
	wg.Wait()
}

func TestOpenAIRouter_DisabledAndMissingConfigErrors(t *testing.T) {
	r := newTestOpenAIRouter(RouterConfig{Enabled: false}, nil)
	_, err := r.Route(context.Background(), RouteRequest{UserInput: "hi"})
	if !errors.Is(err, ErrRouterDisabled) {
		t.Fatalf("expected ErrRouterDisabled, got %v", err)
	}

	r2 := newTestOpenAIRouter(RouterConfig{Enabled: true, BaseURL: "", Model: "m"}, nil)
	if _, err := r2.Route(context.Background(), RouteRequest{UserInput: "hi"}); err == nil {
		t.Fatalf("expected error for empty BaseURL")
	}
}
