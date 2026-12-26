package bot

import (
	"context"
	"testing"

	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/store"
)

type fakeProvider struct {
	sentText string
}

func (f *fakeProvider) Name() string                                   { return "mock" }
func (f *fakeProvider) Start(context.Context, provider.StartOptions) error { return nil }
func (f *fakeProvider) Stop()                                          {}
func (f *fakeProvider) Status() string                                 { return "connected" }
func (f *fakeProvider) Send(_ context.Context, msg provider.OutboundMessage) (string, error) {
	f.sentText = msg.Text
	return "mock-id", nil
}
func (f *fakeProvider) GetConfig(context.Context, string, string) (*provider.BotConfig, error) {
	return &provider.BotConfig{}, nil
}
func (f *fakeProvider) SendTyping(context.Context, string, string, bool) error { return nil }
func (f *fakeProvider) DownloadMedia(context.Context, *provider.Media) ([]byte, error) {
	return nil, nil
}
func (f *fakeProvider) DownloadVoice(context.Context, *provider.Media, int) ([]byte, error) {
	return nil, nil
}

type aiHandlerSpy struct {
	calls  int
	source string
}

func (h *aiHandlerSpy) ChatRoute(_, _, _ string) bool { return true }

func (h *aiHandlerSpy) HandleMessage(_ *store.Bot, _, _, _, externalID string, _ int64) error {
	h.calls++
	h.source = externalID
	return nil
}

func TestAIControlHandlerIsManagerScoped(t *testing.T) {
	spyA, spyB := &aiHandlerSpy{}, &aiHandlerSpy{}
	a := &Manager{}
	b := &Manager{}
	a.SetAIControlHandler(spyA)
	b.SetAIControlHandler(spyB)
	if !a.ChatRoute("bot", "user", "查看我的电脑") {
		t.Fatal("expected ChatRoute true")
	}
	if err := a.HandleMessage(&store.Bot{ID: "bot", AIControlEnabled: true}, "user", "text", "查看我的电脑", "source-one", 0); err != nil {
		t.Fatal(err)
	}
	if spyA.calls != 1 || spyB.calls != 0 {
		t.Fatalf("handler scope %d %d", spyA.calls, spyB.calls)
	}
	if spyA.source != "source-one" {
		t.Fatal("lost original source id")
	}
}
