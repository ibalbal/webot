package skill

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxRegexPatternLen guards against overly complex/huge regex rules.
	MaxRegexPatternLen = 1024
	// maxRegexCacheEntries bounds memory usage of compiled regexes.
	maxRegexCacheEntries = 512
)

// SystemCommandType identifies built-in self-service commands handled before skills.
type SystemCommandType string

const (
	SystemCmdNone    SystemCommandType = ""
	SystemCmdMenu    SystemCommandType = "menu"
	SystemCmdAccount SystemCommandType = "account"
	SystemCmdRedeem  SystemCommandType = "redeem"
)

// SystemCommand represents a parsed system command.
type SystemCommand struct {
	Type SystemCommandType
	Arg  string
}

// MatchResult represents a matched skill and extracted trigger/query.
type MatchResult struct {
	Skill       EffectiveSkill
	TriggerType string
	Trigger     string
	Query       string
}

var (
	menuKeywords = map[string]struct{}{
		"菜单":    {},
		"功能":    {},
		"帮助":    {},
		"menu":  {},
		"help":  {},
		"/menu": {},
		"/help": {},
	}
	accountKeywords = map[string]struct{}{
		"我的":  {},
		"账户":  {},
		"会员":  {},
		"余额":  {},
		"my":  {},
		"/my": {},
	}
	redeemPrefixes = []string{"/redeem", "redeem", "兑换", "卡密"}
)

// Router matches inbound text against system commands and effective skills.
type Router struct {
	mu         sync.RWMutex
	regexCache map[string]*regexp.Regexp
}

// NewRouter creates a new Router with an initialized regex cache.
func NewRouter() *Router {
	return &Router{
		regexCache: make(map[string]*regexp.Regexp),
	}
}

// ValidateTriggerRule validates a TriggerRule before saving it.
func ValidateTriggerRule(rule TriggerRule) error {
	val := strings.TrimSpace(rule.Value)
	if val == "" {
		return fmt.Errorf("trigger value must not be empty")
	}
	switch rule.Type {
	case TriggerSlash, TriggerExact, TriggerPrefix:
		return nil
	case TriggerRegex:
		if len(val) > MaxRegexPatternLen {
			return fmt.Errorf("regex pattern exceeds max length %d", MaxRegexPatternLen)
		}
		if _, err := regexp.Compile(val); err != nil {
			return fmt.Errorf("invalid regex pattern: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unsupported trigger type %q", rule.Type)
	}
}

// MatchSystemCommand checks whether raw text is a system command (menu, account, redeem).
func (r *Router) MatchSystemCommand(raw string) (SystemCommand, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return SystemCommand{}, false
	}
	lower := strings.ToLower(text)

	if _, ok := menuKeywords[lower]; ok {
		return SystemCommand{Type: SystemCmdMenu}, true
	}
	if _, ok := accountKeywords[lower]; ok {
		return SystemCommand{Type: SystemCmdAccount}, true
	}

	for _, prefix := range redeemPrefixes {
		rest, ok := trimPrefixFold(text, prefix)
		if !ok {
			continue
		}
		if rest == "" {
			return SystemCommand{Type: SystemCmdRedeem, Arg: ""}, true
		}
		firstRune, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(firstRune) || firstRune == ':' || firstRune == '：' {
			arg := stripLeadingSeparator(rest)
			return SystemCommand{Type: SystemCmdRedeem, Arg: arg}, true
		}
	}

	return SystemCommand{}, false
}

// MatchSkill finds the best matching enabled skill according to priority:
//  1. slash
//  2. exact
//  3. prefix (longest prefix wins, then lowest SortOrder)
//  4. regex (lowest SortOrder)
func (r *Router) MatchSkill(raw string, skills []EffectiveSkill) (MatchResult, bool) {
	text := strings.TrimSpace(raw)
	if text == "" || len(skills) == 0 {
		return MatchResult{}, false
	}

	// 1. Slash commands.
	if strings.HasPrefix(text, "/") {
		cmdToken, cmdQuery := splitSlashCommand(text)
		var best MatchResult
		found := false
		for _, s := range skills {
			if !s.Enabled {
				continue
			}
			for _, rule := range s.Triggers {
				if rule.Type != TriggerSlash {
					continue
				}
				val := normalizeSlashTrigger(rule.Value)
				if val == "" {
					continue
				}
				if strings.EqualFold(cmdToken, val) {
					cand := MatchResult{
						Skill:       s,
						TriggerType: TriggerSlash,
						Trigger:     val,
						Query:       cmdQuery,
					}
					if !found || isHigherPriority(cand, best) {
						best = cand
						found = true
					}
					break
				}
			}
		}
		if found {
			return best, true
		}
	}

	// 2. Exact match.
	{
		var best MatchResult
		found := false
		for _, s := range skills {
			if !s.Enabled {
				continue
			}
			for _, rule := range s.Triggers {
				if rule.Type != TriggerExact {
					continue
				}
				val := strings.TrimSpace(rule.Value)
				if val == "" {
					continue
				}
				if strings.EqualFold(text, val) {
					cand := MatchResult{
						Skill:       s,
						TriggerType: TriggerExact,
						Trigger:     val,
						Query:       "",
					}
					if !found || isHigherPriority(cand, best) {
						best = cand
						found = true
					}
					break
				}
			}
		}
		if found {
			return best, true
		}
	}

	// 3. Prefix match (longer prefix wins, then lower SortOrder).
	{
		var best MatchResult
		bestPrefixLen := -1
		found := false
		for _, s := range skills {
			if !s.Enabled {
				continue
			}
			for _, rule := range s.Triggers {
				if rule.Type != TriggerPrefix {
					continue
				}
				val := strings.TrimSpace(rule.Value)
				if val == "" {
					continue
				}
				query, matched := matchPrefix(text, val)
				if !matched {
					continue
				}
				prefixLen := utf8.RuneCountInString(val)
				cand := MatchResult{
					Skill:       s,
					TriggerType: TriggerPrefix,
					Trigger:     val,
					Query:       query,
				}
				if !found || prefixLen > bestPrefixLen || (prefixLen == bestPrefixLen && isHigherPriority(cand, best)) {
					best = cand
					bestPrefixLen = prefixLen
					found = true
				}
			}
		}
		if found {
			return best, true
		}
	}

	// 4. Regex match.
	{
		var best MatchResult
		found := false
		for _, s := range skills {
			if !s.Enabled {
				continue
			}
			for _, rule := range s.Triggers {
				if rule.Type != TriggerRegex {
					continue
				}
				pattern := strings.TrimSpace(rule.Value)
				if pattern == "" {
					continue
				}
				re := r.compileRegex(pattern)
				if re == nil {
					continue
				}
				if re.MatchString(text) {
					cand := MatchResult{
						Skill:       s,
						TriggerType: TriggerRegex,
						Trigger:     pattern,
						Query:       text,
					}
					if !found || isHigherPriority(cand, best) {
						best = cand
						found = true
					}
					break
				}
			}
		}
		if found {
			return best, true
		}
	}

	return MatchResult{}, false
}

func (r *Router) compileRegex(pattern string) *regexp.Regexp {
	if len(pattern) > MaxRegexPatternLen {
		return nil
	}
	r.mu.RLock()
	re, ok := r.regexCache[pattern]
	r.mu.RUnlock()
	if ok {
		return re
	}

	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}

	r.mu.Lock()
	if len(r.regexCache) >= maxRegexCacheEntries {
		clear(r.regexCache)
	}
	r.regexCache[pattern] = compiled
	r.mu.Unlock()
	return compiled
}

func isHigherPriority(a, b MatchResult) bool {
	if a.Skill.SortOrder != b.Skill.SortOrder {
		return a.Skill.SortOrder < b.Skill.SortOrder
	}
	return a.Skill.Slug < b.Skill.Slug
}

func normalizeSlashTrigger(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "/") {
		return "/" + v
	}
	return v
}

func splitSlashCommand(text string) (cmd string, query string) {
	idx := strings.IndexFunc(text, unicode.IsSpace)
	if idx < 0 {
		return text, ""
	}
	return text[:idx], strings.TrimSpace(text[idx:])
}

func matchPrefix(text, prefix string) (string, bool) {
	rest, ok := trimPrefixFold(text, prefix)
	if !ok {
		return "", false
	}
	if rest == "" {
		return "", true
	}
	firstRune, _ := utf8.DecodeRuneInString(rest)
	if unicode.IsSpace(firstRune) || firstRune == ':' || firstRune == '：' {
		return stripLeadingSeparator(rest), true
	}
	lastPrefixRune, _ := utf8.DecodeLastRuneInString(prefix)
	if isASCIIAlphaNum(lastPrefixRune) && isASCIIAlphaNum(firstRune) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func stripLeadingSeparator(s string) string {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if strings.HasPrefix(s, ":") {
		s = s[1:]
	} else if strings.HasPrefix(s, "：") {
		s = s[len("："):]
	}
	return strings.TrimSpace(s)
}

func trimPrefixFold(s, prefix string) (string, bool) {
	if prefix == "" {
		return "", false
	}
	sIdx := 0
	for _, pr := range prefix {
		if sIdx >= len(s) {
			return "", false
		}
		sr, size := utf8.DecodeRuneInString(s[sIdx:])
		if sr != pr && unicode.ToLower(sr) != unicode.ToLower(pr) {
			return "", false
		}
		sIdx += size
	}
	return s[sIdx:], true
}

func isASCIIAlphaNum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}
