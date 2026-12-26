package skill

import (
	"container/list"
	"strings"
	"sync"
	"time"
)

const (
	defaultMemoryMaxSessions = 2000
	defaultMemoryMaxTurns    = 4
	defaultMemoryTTL         = 10 * time.Minute
	maxMemoryTurnRunes       = 500
)

type memoryEntry struct {
	key       string
	turns     []ChatTurn
	updatedAt time.Time
}

// ConversationMemory stores bounded short-term per-(bot, sender) conversation turns
// with LRU eviction and inactivity TTL expiration for multi-turn slot filling.
type ConversationMemory struct {
	mu          sync.Mutex
	maxSessions int
	maxTurns    int
	ttl         time.Duration
	now         func() time.Time
	items       map[string]*list.Element
	lru         *list.List // front = most recently used, back = least recently used
}

// NewConversationMemory constructs a thread-safe bounded LRU/TTL ConversationMemory.
func NewConversationMemory(maxSessions, maxTurns int, ttl time.Duration, clock func() time.Time) *ConversationMemory {
	if maxSessions <= 0 {
		maxSessions = defaultMemoryMaxSessions
	}
	if maxTurns <= 0 {
		maxTurns = defaultMemoryMaxTurns
	}
	if ttl <= 0 {
		ttl = defaultMemoryTTL
	}
	if clock == nil {
		clock = time.Now
	}
	return &ConversationMemory{
		maxSessions: maxSessions,
		maxTurns:    maxTurns,
		ttl:         ttl,
		now:         clock,
		items:       make(map[string]*list.Element),
		lru:         list.New(),
	}
}

func memoryKey(botID, senderID string) string {
	return botID + ":" + senderID
}

// Get returns a defensive copy of recent non-expired turns for key.
// Expired entries are evicted immediately.
func (m *ConversationMemory) Get(key string) []ChatTurn {
	if m == nil || key == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	elem, ok := m.items[key]
	if !ok {
		return nil
	}
	entry := elem.Value.(*memoryEntry)
	if m.isExpired(entry, m.now()) {
		m.removeElementLocked(elem)
		return nil
	}

	m.lru.MoveToFront(elem)
	if len(entry.turns) == 0 {
		return nil
	}
	out := make([]ChatTurn, len(entry.turns))
	copy(out, entry.turns)
	return out
}

// Append adds one or more turns for key, pruning expired history, keeping at most
// maxTurns most recent turns, and enforcing maxSessions LRU capacity.
func (m *ConversationMemory) Append(key string, turns ...ChatTurn) {
	if m == nil || key == "" || len(turns) == 0 {
		return
	}

	cleaned := make([]ChatTurn, 0, len(turns))
	for _, t := range turns {
		role := strings.TrimSpace(t.Role)
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(t.Content)
		if content == "" {
			continue
		}
		cleaned = append(cleaned, ChatTurn{
			Role:    role,
			Content: truncateRunes(content, maxMemoryTurnRunes),
		})
	}
	if len(cleaned) == 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	if elem, ok := m.items[key]; ok {
		entry := elem.Value.(*memoryEntry)
		if m.isExpired(entry, now) {
			entry.turns = nil
		}
		entry.turns = append(entry.turns, cleaned...)
		if len(entry.turns) > m.maxTurns {
			entry.turns = append([]ChatTurn(nil), entry.turns[len(entry.turns)-m.maxTurns:]...)
		}
		entry.updatedAt = now
		m.lru.MoveToFront(elem)
		return
	}

	// Evict expired tail items first, then oldest LRU item if at capacity.
	m.evictExpiredTailLocked(now)
	for m.lru.Len() >= m.maxSessions {
		back := m.lru.Back()
		if back == nil {
			break
		}
		m.removeElementLocked(back)
	}

	if len(cleaned) > m.maxTurns {
		cleaned = append([]ChatTurn(nil), cleaned[len(cleaned)-m.maxTurns:]...)
	}
	entry := &memoryEntry{
		key:       key,
		turns:     cleaned,
		updatedAt: now,
	}
	elem := m.lru.PushFront(entry)
	m.items[key] = elem
}

// Clear removes any stored turns for key.
func (m *ConversationMemory) Clear(key string) {
	if m == nil || key == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if elem, ok := m.items[key]; ok {
		m.removeElementLocked(elem)
	}
}

// Len returns the number of currently tracked sessions (before lazy TTL pruning).
func (m *ConversationMemory) Len() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lru.Len()
}

func (m *ConversationMemory) isExpired(entry *memoryEntry, now time.Time) bool {
	return now.Sub(entry.updatedAt) > m.ttl
}

func (m *ConversationMemory) evictExpiredTailLocked(now time.Time) {
	for {
		back := m.lru.Back()
		if back == nil {
			return
		}
		entry := back.Value.(*memoryEntry)
		if !m.isExpired(entry, now) {
			return
		}
		m.removeElementLocked(back)
	}
}

func (m *ConversationMemory) removeElementLocked(elem *list.Element) {
	entry := elem.Value.(*memoryEntry)
	delete(m.items, entry.key)
	m.lru.Remove(elem)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}
