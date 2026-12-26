package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/openilink/openilink-hub/internal/messaging"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/push"
	"github.com/openilink/openilink-hub/internal/sink"
	"github.com/openilink/openilink-hub/internal/storage"
	"github.com/openilink/openilink-hub/internal/store"
)

const maxConcurrentDownloads = 5

// InboundContext carries a newly persisted inbound message into an InboundHandler
// (such as the v2 skill routing engine).
type InboundContext struct {
	Bot               *store.Bot
	Instance          *Instance
	Message           provider.InboundMessage
	SourceMessageDBID int64
	MsgType           string
	Content           string
}

// InboundHandler processes an inbound message and returns true if handled.
type InboundHandler func(ctx context.Context, in InboundContext) bool

// Manager manages all active bot instances.
type Manager struct {
	typingMu         sync.Mutex
	typingSessions   map[string]*typingSession
	aiControlHandler AIControlHandler
	inboundHandler   InboundHandler
	mu               sync.RWMutex
	instances        map[string]*Instance
	store            store.Store
	aiSink           *sink.AI      // AI sink (bot-level)
	storage          storage.Store // optional, for media files
	baseURL          string        // server origin for proxy URLs
	dlSem            chan struct{} // semaphore for concurrent media downloads
	pushHub          *push.Hub     // browser push WebSocket
}

func NewManager(s store.Store, aiSink *sink.AI, st storage.Store, baseURL string) *Manager {
	return &Manager{
		instances: make(map[string]*Instance),
		store:     s,
		aiSink:    aiSink,
		storage:   st,
		baseURL:   baseURL,
		dlSem:     make(chan struct{}, maxConcurrentDownloads),
	}
}

// SetPushHub sets the browser push WebSocket hub.
func (m *Manager) SetPushHub(hub *push.Hub) {
	m.pushHub = hub
}

// SetInboundHandler registers a pluggable inbound message handler (e.g. skill engine).
func (m *Manager) SetInboundHandler(h InboundHandler) {
	m.mu.Lock()
	m.inboundHandler = h
	m.mu.Unlock()
}

// AISink returns the configured AI chat runner.
func (m *Manager) AISink() *sink.AI {
	return m.aiSink
}

func (m *Manager) StartAll(ctx context.Context) {
	bots, err := m.store.GetAllBots()
	if err != nil {
		slog.Error("failed to load bots", "err", err)
		return
	}
	for _, b := range bots {
		if len(b.Credentials) == 0 || string(b.Credentials) == "{}" {
			continue
		}
		if b.Status == "session_expired" {
			slog.Info("skip expired bot", "bot", b.ID)
			continue
		}
		if err := m.StartBot(ctx, &b); err != nil {
			slog.Error("failed to start bot", "bot", b.ID, "err", err)
		}
	}
	slog.Info("started all bots", "count", len(bots))

	go m.reminderLoop(ctx)
}

func (m *Manager) StartBot(ctx context.Context, bot *store.Bot) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	factory, ok := provider.Get(bot.Provider)
	if !ok {
		slog.Error("unknown provider", "provider", bot.Provider, "bot", bot.ID)
		return nil
	}
	latest, err := m.store.GetBot(bot.ID)
	if err != nil {
		return fmt.Errorf("load bot AI settings: %w", err)
	}
	if old, ok := m.instances[bot.ID]; ok {
		old.Stop()
	}

	p := factory()
	inst := NewInstance(bot.ID, p)
	if bot.Provider == "ilink" {
		inst.Provider = messaging.Guard(p, m.store, bot.ID)
	}
	inst.UserID = bot.UserID
	inst.setAISettings(AISettings{Enabled: latest.AIEnabled, Model: latest.AIModel})

	err = p.Start(ctx, provider.StartOptions{
		Credentials: bot.Credentials,
		SyncState:   bot.SyncState,
		OnMessage: func(msg provider.InboundMessage) {
			m.onInbound(inst, msg)
		},
		OnStatus: func(status string) {
			if err := m.store.UpdateBotStatus(bot.ID, status); err != nil {
				slog.Error("update bot status failed", "bot", bot.ID, "status", status, "err", err)
			}
			m.onStatusChange(inst, status)
		},
		OnSyncUpdate: func(state json.RawMessage) {
			if err := m.store.UpdateBotSyncState(bot.ID, state); err != nil {
				slog.Error("update sync state failed", "bot", bot.ID, "err", err)
			}
		},
	})
	if err != nil {
		return err
	}

	m.instances[bot.ID] = inst
	slog.Info("bot started", "bot", bot.ID, "provider", bot.Provider)

	go m.recoverUnprocessed(inst)
	return nil
}

func (m *Manager) StopBot(botDBID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if inst, ok := m.instances[botDBID]; ok {
		inst.Stop()
		delete(m.instances, botDBID)
	}
}

func (m *Manager) GetInstance(botDBID string) (*Instance, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst, ok := m.instances[botDBID]
	return inst, ok
}

// UpdateBotAIEnabled serializes persistence and the running instance update.
func (m *Manager) UpdateBotAIEnabled(botDBID string, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.UpdateBotAIEnabled(botDBID, enabled); err != nil {
		return err
	}
	if inst, ok := m.instances[botDBID]; ok {
		inst.setAIEnabled(enabled)
	}
	return nil
}

func (m *Manager) UpdateBotAIModel(botDBID, model string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.UpdateBotAIModel(botDBID, model); err != nil {
		return err
	}
	if inst, ok := m.instances[botDBID]; ok {
		inst.setAIModel(model)
	}
	return nil
}

// SetBotAIModel satisfies sink.BotModelSyncer for /model, which has already
// persisted its change.
func (m *Manager) SetBotAIModel(botDBID, _ string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if inst, ok := m.instances[botDBID]; ok {
		latest, err := m.store.GetBot(botDBID)
		if err != nil {
			slog.Error("sync bot AI model failed", "bot", botDBID, "err", err)
			return
		}
		inst.setAIModel(latest.AIModel)
	}
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inst := range m.instances {
		inst.Stop()
	}
	m.instances = make(map[string]*Instance)
}

func (m *Manager) reminderLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.checkReminders()
		}
	}
}

func (m *Manager) checkReminders() {
	bots, err := m.store.GetBotsNeedingReminder()
	if err != nil {
		slog.Error("reminder check failed", "err", err)
		return
	}
	for _, bot := range bots {
		inst, ok := m.GetInstance(bot.ID)
		if !ok {
			continue
		}

		hours := bot.ReminderHours
		remaining := 24 - hours
		text := fmt.Sprintf("[系统提醒] 您的 Bot 已超过 %d 小时未收到消息，距离会话过期还有约 %d 小时。请在微信里回复任意消息以刷新 24 小时窗口。", hours, remaining)

		_, err := inst.Send(context.Background(), provider.OutboundMessage{
			Text: text,
		})
		if err != nil {
			slog.Error("reminder send failed", "bot", bot.ID, "err", err)
			continue
		}

		if err := m.store.MarkBotReminded(bot.ID); err != nil {
			slog.Error("mark reminded failed", "bot", bot.ID, "err", err)
		}
		slog.Info("reminder sent", "bot", bot.ID, "hours", hours)
	}
}

// RetryMediaDownload retries downloading media for a failed message.
func (m *Manager) RetryMediaDownload(msgID int64) error {
	msg, err := m.store.GetMessage(msgID)
	if err != nil {
		return err
	}

	var items []provider.MessageItem
	if err := json.Unmarshal(msg.ItemList, &items); err != nil || len(items) == 0 {
		return fmt.Errorf("no items in message")
	}
	var mediaItem *provider.MessageItem
	for i := range items {
		if items[i].Media != nil && items[i].Media.EncryptQueryParam != "" {
			mediaItem = &items[i]
			break
		}
	}
	if mediaItem == nil {
		return fmt.Errorf("no media item found")
	}

	inst, ok := m.GetInstance(msg.BotID)
	if !ok {
		return fmt.Errorf("bot not connected")
	}

	_ = m.store.UpdateMediaStatusByID(msgID, "downloading", nil)
	slog.Info("media retry start", "msgID", msgID)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("media retry panic", "msgID", msgID, "err", r)
				_ = m.store.UpdateMediaStatusByID(msgID, "failed", nil)
			}
		}()

		fakeMsg := provider.InboundMessage{
			ExternalID: fmt.Sprintf("retry-%d", msgID),
			Items:      []provider.MessageItem{*mediaItem},
		}
		m.processMedia(inst, &fakeMsg)

		item := fakeMsg.Items[0]
		status := "failed"
		keys := map[string]string{}
		if item.Media.StorageKey != "" {
			keys["0"] = item.Media.StorageKey
			status = "ready"
		} else if item.Media.URL != "" {
			keys["0"] = item.Media.URL
			status = "ready"
		}
		keysJSON, _ := json.Marshal(keys)
		_ = m.store.UpdateMediaStatusByID(msgID, status, keysJSON)
		slog.Info("media retry done", "msgID", msgID, "status", status)
	}()
	return nil
}

func (m *Manager) onStatusChange(inst *Instance, status string) {
	if m.pushHub == nil || inst.UserID == "" {
		return
	}
	m.pushHub.Notify(inst.UserID, inst.DBID, push.NewEnvelope(push.EventBotStatus, push.BotEvent{
		BotID:  inst.DBID,
		Status: status,
	}))
}

func (m *Manager) onInbound(inst *Instance, msg provider.InboundMessage) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("onInbound panic", "bot", inst.DBID, "msg", msg.ExternalID, "err", r)
		}
	}()

	parsed := m.parseMessage(msg)

	// Phase 1: Store/upsert message
	result := m.storeMessage(inst, msg, parsed)
	if !result.Inserted {
		return
	}
	msgID := result.ID
	parsed.sourceMessageDBID = msgID

	defer m.notifyPush(inst)

	// Phase 1b: Async media download
	if parsed.hasMedia && msgID > 0 {
		go m.downloadMedia(inst, msg, msgID)
	}

	// Show typing indicator while delivering.
	typingDone := m.startTyping(inst, msg)

	m.dispatchInbound(inst, msg, parsed, msgID)

	typingDone()

	if err := m.store.MarkProcessed(msgID); err != nil {
		slog.Error("mark processed failed", "bot", inst.DBID, "msg", msgID, "err", err)
	}
}

func (m *Manager) dispatchInbound(inst *Instance, msg provider.InboundMessage, parsed parsedMessage, msgID int64) {
	m.mu.RLock()
	customHandler := m.inboundHandler
	m.mu.RUnlock()

	if customHandler != nil {
		b, err := m.store.GetBot(inst.DBID)
		if err == nil && b != nil {
			if customHandler(context.Background(), InboundContext{
				Bot:               b,
				Instance:          inst,
				Message:           msg,
				SourceMessageDBID: msgID,
				MsgType:           parsed.msgType,
				Content:           parsed.content,
			}) {
				return
			}
		}
	}

	// Default built-in pipeline: AI control captured chat/commands -> AI chat sink
	if !m.tryDeliverAIControlChat(inst, msg, parsed) {
		m.deliverToAI(inst, msg, parsed, msgID)
	}
}

func (m *Manager) notifyPush(inst *Instance) {
	if m.pushHub == nil || inst.UserID == "" {
		return
	}
	m.pushHub.Notify(inst.UserID, inst.DBID, push.NewEnvelope(push.EventMessageNew, push.BotEvent{
		BotID: inst.DBID,
	}))
}

type parsedMessage struct {
	sourceMessageDBID int64
	msgType           string
	content           string
	hasMedia          bool
}

func (m *Manager) parseMessage(msg provider.InboundMessage) parsedMessage {
	msgType := "text"
	content := ""
	hasMedia := false
	for _, item := range msg.Items {
		switch item.Type {
		case "text":
			content = item.Text
		case "image", "voice", "file", "video":
			msgType = item.Type
			if content == "" {
				if item.Text != "" {
					content = item.Text
				} else if item.FileName != "" {
					content = item.FileName
				} else {
					content = "[" + item.Type + "]"
				}
			}
		}
		if item.Media != nil && item.Media.EncryptQueryParam != "" {
			hasMedia = true
		}
	}
	return parsedMessage{msgType: msgType, content: content, hasMedia: hasMedia}
}

func (m *Manager) buildDBMessage(botDBID string, msg provider.InboundMessage, p parsedMessage) *store.Message {
	var raw *json.RawMessage
	if msg.Raw != nil {
		r := json.RawMessage(msg.Raw)
		raw = &r
	}

	var messageID *int64
	if id, err := strconv.ParseInt(msg.ExternalID, 10, 64); err == nil {
		messageID = &id
	}

	itemList, _ := json.Marshal(msg.Items)
	mediaStatus := ""
	if p.hasMedia {
		mediaStatus = "downloading"
	}

	return &store.Message{
		BotID:        botDBID,
		Direction:    "inbound",
		MessageID:    messageID,
		FromUserID:   msg.Sender,
		ToUserID:     msg.Recipient,
		CreateTimeMs: &msg.Timestamp,
		SessionID:    msg.SessionID,
		GroupID:      msg.GroupID,
		MessageState: msg.MessageState,
		ItemList:     itemList,
		ContextToken: msg.ContextToken,
		MediaStatus:  mediaStatus,
		Raw:          raw,
	}
}

func (m *Manager) storeMessage(inst *Instance, msg provider.InboundMessage, p parsedMessage) store.SaveResult {
	dbMsg := m.buildDBMessage(inst.DBID, msg, p)
	result, _ := m.store.SaveMessage(dbMsg)
	if result.Inserted {
		if err := m.store.IncrBotMsgCount(inst.DBID); err != nil {
			slog.Error("incr msg count failed", "bot", inst.DBID, "err", err)
		}
	}
	return result
}

func (m *Manager) recoverUnprocessed(inst *Instance) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("recoverUnprocessed panic", "bot", inst.DBID, "err", r)
		}
	}()

	msgs, err := m.store.GetUnprocessedMessages(inst.DBID, 100)
	if err != nil {
		slog.Error("load unprocessed messages failed", "bot", inst.DBID, "err", err)
		return
	}
	if len(msgs) == 0 {
		return
	}
	slog.Info("recovering unprocessed messages", "bot", inst.DBID, "count", len(msgs))

	for i := range msgs {
		msg := rebuildInbound(&msgs[i])
		parsed := m.parseMessage(msg)
		parsed.sourceMessageDBID = msgs[i].ID

		if msgs[i].MediaStatus == "downloading" && parsed.hasMedia {
			go m.downloadMedia(inst, msg, msgs[i].ID)
		}

		m.dispatchInbound(inst, msg, parsed, msgs[i].ID)
		m.notifyPush(inst)

		if err := m.store.MarkProcessed(msgs[i].ID); err != nil {
			slog.Error("mark recovered msg processed failed", "id", msgs[i].ID, "err", err)
		}
	}
	slog.Info("recovery complete", "bot", inst.DBID, "count", len(msgs))
}

func rebuildInbound(dbm *store.Message) provider.InboundMessage {
	externalID := ""
	if dbm.MessageID != nil {
		externalID = fmt.Sprintf("%d", *dbm.MessageID)
	}
	var ts int64
	if dbm.CreateTimeMs != nil {
		ts = *dbm.CreateTimeMs
	}

	var items []provider.MessageItem
	if len(dbm.ItemList) > 0 {
		_ = json.Unmarshal(dbm.ItemList, &items)
	}

	return provider.InboundMessage{
		ExternalID:   externalID,
		Sender:       dbm.FromUserID,
		Recipient:    dbm.ToUserID,
		GroupID:      dbm.GroupID,
		Timestamp:    ts,
		MessageState: dbm.MessageState,
		Items:        items,
		ContextToken: dbm.ContextToken,
		SessionID:    dbm.SessionID,
	}
}

func (m *Manager) downloadMedia(inst *Instance, msg provider.InboundMessage, msgID int64) {
	m.dlSem <- struct{}{}
	defer func() { <-m.dlSem }()

	defer func() {
		if r := recover(); r != nil {
			slog.Error("media download panic", "err", r, "bot", inst.DBID)
			_ = m.store.UpdateMediaStatus(inst.DBID, "failed", nil)
		}
	}()

	slog.Info("media download start", "bot", inst.DBID, "msg", msg.ExternalID)
	silkKeys := m.processMedia(inst, &msg)

	keys := map[string]string{}
	status := "failed"
	for i, item := range msg.Items {
		if item.Media == nil {
			continue
		}
		idx := fmt.Sprintf("%d", i)
		if item.Media.StorageKey != "" {
			keys[idx] = item.Media.StorageKey
			status = "ready"
		} else if item.Media.URL != "" {
			keys[idx] = item.Media.URL
			status = "ready"
		}
		if item.Media.ThumbURL != "" {
			keys[idx+"_thumb"] = item.Media.ThumbURL
		}
		if sk, ok := silkKeys[i]; ok {
			keys[idx+"_silk"] = sk
		}
	}

	keysJSON, _ := json.Marshal(keys)
	if err := m.store.UpdateMediaStatus(inst.DBID, status, keysJSON); err != nil {
		slog.Error("media status update failed", "bot", inst.DBID, "err", err)
	}
	slog.Info("media download done", "bot", inst.DBID, "msg", msg.ExternalID, "status", status)
}

func (m *Manager) deliverToAI(inst *Instance, msg provider.InboundMessage, p parsedMessage, msgID int64) {
	settings := inst.AISettings()
	if m.aiSink == nil || !settings.Enabled {
		return
	}
	d := sink.Delivery{
		TypingManaged: true,
		BotDBID:       inst.DBID,
		Provider:      inst.Provider,
		Message:       msg,
		SeqID:         msgID,
		MsgType:       p.msgType,
		Content:       p.content,
		AIEnabled:     true,
		AIModel:       settings.Model,
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Error("ai sink panic", "bot", inst.DBID, "err", r)
		}
	}()
	m.aiSink.Handle(d)
}

func (m *Manager) processMedia(inst *Instance, msg *provider.InboundMessage) map[int]string {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	silkKeys := map[int]string{}
	for i := range msg.Items {
		item := &msg.Items[i]
		if item.Media == nil || item.Media.EncryptQueryParam == "" {
			continue
		}

		if m.storage != nil {
			var data []byte
			var err error

			if item.Type == "voice" {
				rawSilk, rawErr := inst.Provider.DownloadMedia(ctx, item.Media)
				if rawErr == nil && len(rawSilk) > 0 {
					now := time.Now()
					silkKey := fmt.Sprintf("%s/%d/%02d/%02d/%s_%d_raw.silk",
						inst.DBID, now.Year(), now.Month(), now.Day(),
						msg.ExternalID, i)
					if _, err := m.storage.Put(ctx, silkKey, "audio/silk", rawSilk); err == nil {
						silkKeys[i] = silkKey
					}
				}
				data, err = m.downloadVoiceWithFallback(ctx, inst, item)
			} else {
				data, err = inst.Provider.DownloadMedia(ctx, item.Media)
			}
			if err != nil {
				slog.Error("media download failed", "bot", inst.DBID, "type", item.Type, "err", err)
				continue
			}
			ext := mediaExt(item.Type)
			ct := mediaContentType(item.Type)
			now := time.Now()
			key := fmt.Sprintf("%s/%d/%02d/%02d/%s_%d%s",
				inst.DBID, now.Year(), now.Month(), now.Day(),
				msg.ExternalID, i, ext)
			u, err := m.storage.Put(ctx, key, ct, data)
			if err != nil {
				slog.Error("media store failed", "bot", inst.DBID, "key", key, "err", err)
				continue
			}
			item.Media.URL = u
			item.Media.StorageKey = key
			item.Media.FileSize = int64(len(data))

			if (item.Type == "video" || item.Type == "image") && item.Media.ThumbEQP != "" {
				thumbData, err := inst.Provider.DownloadMedia(ctx, &provider.Media{
					EncryptQueryParam: item.Media.ThumbEQP,
					AESKey:            item.Media.ThumbAESKey,
					URL:               item.Media.ThumbURL,
				})
				if err == nil {
					thumbKey := fmt.Sprintf("%s/%d/%02d/%02d/%s_%d_thumb.jpg",
						inst.DBID, now.Year(), now.Month(), now.Day(),
						msg.ExternalID, i)
					if thumbURL, err := m.storage.Put(ctx, thumbKey, "image/jpeg", thumbData); err == nil {
						item.Media.ThumbURL = thumbURL
					}
				}
			}
		} else {
			q := url.Values{}
			q.Set("bot", inst.DBID)
			q.Set("eqp", item.Media.EncryptQueryParam)
			q.Set("aes", item.Media.AESKey)
			q.Set("ct", mediaContentType(item.Type))
			item.Media.URL = fmt.Sprintf("%s/api/v1/channels/media?%s", m.baseURL, q.Encode())
		}
	}
	return silkKeys
}

func (m *Manager) downloadVoiceWithFallback(ctx context.Context, inst *Instance, item *provider.MessageItem) ([]byte, error) {
	data, err := inst.Provider.DownloadVoice(ctx, item.Media, 24000)
	if err == nil {
		slog.Info("voice decoded", "rate", 24000)
		return data, nil
	}
	slog.Warn("voice decode 24kHz failed, trying fallback", "err", err)

	data, err = inst.Provider.DownloadVoice(ctx, item.Media, 16000)
	if err == nil {
		slog.Info("voice decoded", "rate", 16000)
		return data, nil
	}
	slog.Warn("voice decode 16kHz failed, storing raw", "err", err)

	data, err = inst.Provider.DownloadMedia(ctx, item.Media)
	if err != nil {
		return nil, err
	}
	item.Type = "file"
	slog.Info("voice stored as raw file")
	return data, nil
}

func mediaExt(itemType string) string {
	switch itemType {
	case "image":
		return ".jpg"
	case "voice":
		return ".wav"
	case "video":
		return ".mp4"
	default:
		return ""
	}
}

func mediaContentType(itemType string) string {
	switch itemType {
	case "image":
		return "image/jpeg"
	case "voice":
		return "audio/wav"
	case "video":
		return "video/mp4"
	case "file":
		return "application/octet-stream"
	default:
		return "application/octet-stream"
	}
}
