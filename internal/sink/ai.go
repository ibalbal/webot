package sink

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/ai"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store"
)

const typingTimeout = 30 * time.Second
const maxImageBytes = 20 * 1024 * 1024 // 20MB

// BotModelSyncer allows the AI sink to sync an in-memory bot's model after a
// /model switch without importing the bot package (which would create a cycle).
type BotModelSyncer interface {
	SetBotAIModel(botDBID, model string)
}

// AI calls an OpenAI-compatible chat completion API and sends the reply
// back through the bot.
type AI struct {
	Store      store.Store
	Storage    storage.Store
	BotManager BotModelSyncer
}

func (s *AI) Name() string { return "ai" }

func (s *AI) Handle(d Delivery) {
	if !d.AIEnabled {
		return
	}
	if d.MsgType != "text" && d.MsgType != "image" {
		return
	}
	if d.MsgType == "text" && d.Content == "" {
		return
	}
	if d.MsgType == "text" {
		trimmed := strings.TrimSpace(d.Content)
		if strings.HasPrefix(trimmed, "@") {
			return
		}
		if strings.HasPrefix(trimmed, "/") {
			s.handleCommand(d, trimmed)
			return
		}
	}
	s.reply(d)
}

func (s *AI) handleCommand(d Delivery, cmd string) {
	parts := strings.Fields(cmd)
	if len(parts) == 0 || parts[0] != "/model" {
		return
	}

	global, _ := s.Store.ListConfigByPrefix("ai.")
	availableRaw := global["ai.available_models"]
	var available []string
	if availableRaw != "" {
		if err := json.Unmarshal([]byte(availableRaw), &available); err != nil {
			slog.Warn("ai: malformed ai.available_models config", "err", safehttp.WithoutURL(err))
		}
	}

	sendText := func(text string) {
		_, _ = d.Provider.Send(context.Background(), provider.OutboundMessage{
			Recipient: d.Message.Sender,
			Text:      text,
		})
	}

	if len(parts) == 1 {
		if len(available) == 0 {
			sendText("没有可用的模型列表，请联系管理员配置。")
			return
		}
		current := d.AIModel
		if current == "" {
			current = global["ai.model"]
		}
		var lines []string
		for _, m := range available {
			mark := "  "
			if m == current {
				mark = "✓ "
			}
			lines = append(lines, mark+m)
		}
		sendText("可用模型：\n" + strings.Join(lines, "\n"))
		return
	}

	requested := parts[1]
	valid := false
	for _, m := range available {
		if m == requested {
			valid = true
			break
		}
	}
	if !valid {
		sendText("模型不在可用列表中，请用 /model 查看可用模型。")
		return
	}

	if err := s.Store.UpdateBotAIModel(d.BotDBID, requested); err != nil {
		sendText("切换失败，请稍后重试。")
		return
	}
	if s.BotManager != nil {
		s.BotManager.SetBotAIModel(d.BotDBID, requested)
	}
	sendText("已切换到模型：" + requested)
}

// ResolveConfig merges the global AI config with an optional bot-specific model override.
func (s *AI) ResolveConfig(botModel string) store.AIConfig {
	cfg := s.resolveGlobalConfig()
	if botModel != "" {
		cfg.Model = botModel
	}
	return cfg
}

// CompleteText runs a single LLM completion using the bot's conversation history
// and returns the formatted reply text (without sending it via the provider).
func (s *AI) CompleteText(ctx context.Context, botID, botModel, sender, text string, images []ai.ImageData) (reply string, rawContent string, err error) {
	cfg := s.ResolveConfig(botModel)
	if cfg.APIKey == "" {
		return "", "", fmt.Errorf("AI 未配置 API Key")
	}

	var resolver ai.MediaResolver
	if s.Storage != nil {
		resolver = func(ctx context.Context, key string) ([]byte, error) {
			return s.Storage.Get(ctx, key)
		}
	}

	messages := ai.BuildMessages(ctx, cfg, s.Store, botID, sender, text, images, resolver)
	result, err := ai.CompleteMessages(ctx, cfg, messages, nil)
	if err != nil {
		return "", "", err
	}

	reply = result.Content
	if result.Thinking != "" && !cfg.HideThinking {
		reply = "💭 " + result.Thinking + "\n\n" + reply
	}
	if cfg.StripMarkdown {
		reply = ai.StripMarkdown(reply)
	}
	return reply, result.Content, nil
}

func (s *AI) reply(d Delivery) {
	cfg := s.ResolveConfig(d.AIModel)
	if cfg.APIKey == "" {
		slog.Warn("ai reply skipped: no api key", "bot", d.BotDBID)
		return
	}

	ctx := context.Background()
	sender := d.Message.Sender

	// Typing indicator
	var typingTicket string
	if !d.TypingManaged && d.Message.ContextToken != "" {
		if bcfg, err := d.Provider.GetConfig(ctx, sender, d.Message.ContextToken); err == nil && bcfg.TypingTicket != "" {
			typingTicket = bcfg.TypingTicket
			_ = d.Provider.SendTyping(ctx, sender, typingTicket, true)
			go func() {
				time.Sleep(typingTimeout)
				_ = d.Provider.SendTyping(context.Background(), sender, typingTicket, false)
			}()
		}
	}

	// Download images from current message if it's an image type
	var currentImages []ai.ImageData
	text := d.Content
	if d.MsgType == "image" {
		text = ""
		for _, item := range d.Message.Items {
			if item.Type == "text" && item.Text != "" {
				text = item.Text
			}
			if item.Type == "image" && item.Media != nil && item.Media.EncryptQueryParam != "" {
				data, err := d.Provider.DownloadMedia(ctx, item.Media)
				if err != nil {
					slog.Warn("ai: download image failed", "bot", d.BotDBID, "err", safehttp.WithoutURL(err))
					continue
				}
				if len(data) == 0 {
					continue
				}
				if len(data) > maxImageBytes {
					slog.Warn("ai: image too large, skipping", "bot", d.BotDBID, "size", len(data))
					continue
				}
				currentImages = append(currentImages, ai.ImageData{
					Data:        data,
					ContentType: http.DetectContentType(data),
				})
			}
		}
		if len(currentImages) == 0 && text == "" {
			return
		}
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "@") {
			return
		}
	}

	reply, rawContent, err := s.CompleteText(ctx, d.BotDBID, d.AIModel, sender, text, currentImages)
	s.stopTyping(d, typingTicket)
	if err != nil {
		slog.Error("ai completion failed", "bot", d.BotDBID, "err", safehttp.WithoutURL(err))
		s.sendErrorNotice(d, sender)
		return
	}

	if reply == "" {
		return
	}

	if _, err := d.Provider.Send(ctx, provider.OutboundMessage{
		Recipient: sender,
		Text:      reply,
	}); err != nil {
		slog.Error("ai reply send failed", "bot", d.BotDBID, "err", safehttp.WithoutURL(err))
		return
	}

	// Save only the content (not thinking) to message history to avoid polluting context
	itemList, _ := json.Marshal([]map[string]any{{"type": "text", "text": rawContent}})
	_, _ = s.Store.SaveMessage(&store.Message{
		BotID:       d.BotDBID,
		Direction:   "outbound",
		ToUserID:    sender,
		MessageType: 2,
		ItemList:    itemList,
	})
}

func (s *AI) stopTyping(d Delivery, ticket string) {
	if ticket != "" {
		_ = d.Provider.SendTyping(context.Background(), d.Message.Sender, ticket, false)
	}
}

func (s *AI) sendErrorNotice(d Delivery, recipient string) {
	if _, sendErr := d.Provider.Send(context.Background(), provider.OutboundMessage{
		Recipient: recipient,
		Text:      "⚠️ AI 回复失败，请稍后重试。",
	}); sendErr != nil {
		slog.Error("ai error notice send failed", "bot", d.BotDBID, "err", sendErr)
	}
}

func (s *AI) resolveGlobalConfig() store.AIConfig {
	global, _ := s.Store.ListConfigByPrefix("ai.")
	if global["ai.api_key"] == "" {
		return store.AIConfig{}
	}
	var cfg store.AIConfig
	cfg.Source = "builtin"
	cfg.BaseURL = global["ai.base_url"]
	cfg.APIKey = global["ai.api_key"]
	cfg.Model = global["ai.model"]
	cfg.SystemPrompt = global["ai.system_prompt"]
	cfg.HideThinking = global["ai.hide_thinking"] == "true"
	cfg.StripMarkdown = global["ai.strip_markdown"] == "true"
	if v := global["ai.max_history"]; v != "" {
		fmt.Sscanf(v, "%d", &cfg.MaxHistory)
	}
	if v := global["ai.custom_headers"]; v != "" {
		cfg.CustomHeaders = parseCustomHeaders(v)
	}
	return cfg
}

func parseCustomHeaders(raw string) map[string]string {
	var arr [][2]string
	if json.Unmarshal([]byte(raw), &arr) == nil {
		m := make(map[string]string, len(arr))
		for _, pair := range arr {
			if pair[0] != "" {
				m[pair[0]] = pair[1]
			}
		}
		if len(m) == 0 {
			return nil
		}
		return m
	}
	var obj map[string]string
	if json.Unmarshal([]byte(raw), &obj) == nil {
		if len(obj) == 0 {
			return nil
		}
		return obj
	}
	return nil
}
