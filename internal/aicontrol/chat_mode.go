package aicontrol

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/openilink/openilink-hub/internal/store"
)

const chatMenuLifetime = 15 * 60

// ChatMode persists the explicitly selected conversation environment.
type ChatMode struct {
	BotID     string `json:"bot_id"`
	SenderID  string `json:"sender_id"`
	SessionID string `json:"session_id"`
}

// ChatMenu stores exactly the device numbers the sender saw, never a freshly
// sorted list that could silently send a later selection to another computer.
type ChatMenu struct {
	BotID     string   `json:"bot_id"`
	SenderID  string   `json:"sender_id"`
	DeviceIDs []string `json:"device_ids"`
	ExpiresAt int64    `json:"expires_at"`
}

// isNaturalExit matches natural-language requests to leave computer control mode.
func isNaturalExit(content string) bool {
	s := strings.ToLower(strings.TrimSpace(content))
	s = strings.TrimRight(s, "。！!？?~～")
	switch s {
	case "退出", "退出电脑", "退出控制", "断开电脑", "结束电脑控制", "退出电脑环境", "断开连接", "关闭电脑控制", "exit", "/exit":
		return true
	}
	return false
}

// isNaturalListDevices matches natural-language requests to view bound computers.
func isNaturalListDevices(content string) bool {
	s := strings.ToLower(strings.TrimSpace(content))
	s = strings.TrimRight(s, "。！!？?~～")
	switch s {
	case "list", "电脑", "电脑列表", "我的电脑", "在线电脑", "查看电脑", "看看电脑",
		"查看我的电脑", "看看我的电脑", "查看绑定电脑", "看看绑定电脑", "看看我绑定的电脑",
		"有哪些电脑", "有哪些电脑在线", "绑定了哪些电脑", "查看在线电脑":
		return true
	}
	if strings.Contains(s, "哪些电脑") || strings.Contains(s, "电脑列表") || (strings.Contains(s, "绑定") && strings.Contains(s, "电脑") && !strings.Contains(s, "连")) {
		return true
	}
	return false
}

// parseNaturalConnect parses natural connect requests such as:
// "连接电脑", "连接 1", "连接第1台电脑", "连一下 Mac", "进入电脑", "连接 Mac claude project".
func parseNaturalConnect(content string) (target, engine, workspace string, ok bool) {
	s := strings.TrimSpace(content)
	s = strings.TrimRight(s, "。！!？?~～")
	lower := strings.ToLower(s)
	prefixes := []string{
		"连接到", "连接上", "连接", "连一下", "连上", "切换到", "切换电脑", "进入电脑", "进入", "打开电脑", "connect", "con",
	}
	rest := ""
	matched := false
	for _, p := range prefixes {
		if strings.HasPrefix(lower, p) {
			rest = strings.TrimSpace(s[len(p):])
			matched = true
			break
		}
	}
	if !matched {
		return "", "", "", false
	}
	// Avoid hijacking long natural tasks like "进入项目目录帮我查一下启动报错"
	if len([]rune(rest)) > 36 {
		return "", "", "", false
	}
	// Strip filler words like "电脑", "我的", "第", "台", "号"
	clean := strings.TrimSpace(rest)
	for _, noise := range []string{"我的电脑", "电脑环境", "电脑", "我的"} {
		clean = strings.TrimSpace(strings.ReplaceAll(clean, noise, " "))
	}
	parts := strings.Fields(clean)
	if len(parts) == 0 {
		// Pure "连接电脑" / "进入电脑"
		if strings.Contains(lower, "电脑") || lower == "connect" {
			return "", "", "", true
		}
		return "", "", "", false
	}
	// Handle "第1台" / "1号"
	first := strings.TrimPrefix(parts[0], "第")
	first = strings.TrimSuffix(first, "台")
	first = strings.TrimSuffix(first, "号")
	parts[0] = first
	target = parts[0]
	for _, extra := range parts[1:] {
		el := strings.ToLower(extra)
		if el == "codex" || el == "claude" {
			engine = el
		} else if workspace == "" {
			workspace = extra
		}
	}
	return target, engine, workspace, true
}

// ChatRoute returns true ONLY when the sender already has an active computer
// control environment for this bot. All initial entry now goes through the AI
// Intent Router (natural language) instead of /webot slash commands.
func (s *Service) ChatRoute(botID, sender, content string) bool {
	if botID == "" || sender == "" {
		return false
	}
	bot, err := s.store.GetBot(botID)
	if err != nil || bot == nil || !bot.AIControlEnabled {
		return false
	}
	if err := s.syncOwnerGrantsForBot(bot); err != nil {
		return false
	}
	active := false
	_ = s.read(func(st *State) error {
		mode := st.ChatModes[selectionKey(botID, sender)]
		active = mode != nil && mode.BotID == botID && mode.SenderID == sender
		return nil
	})
	return active
}

// HasAuthorizedAccess reports whether sender is authorized to use AI Control on botID
// (either as the bound bot owner or via an explicit grant).
func (s *Service) HasAuthorizedAccess(botID, sender string) bool {
	if botID == "" || sender == "" {
		return false
	}
	bot, err := s.store.GetBot(botID)
	if err != nil || bot == nil || !bot.AIControlEnabled {
		return false
	}
	_ = s.syncOwnerGrantsForBot(bot)
	allowed := false
	_ = s.read(func(st *State) error {
		for _, g := range st.Grants {
			if g.OwnerID == bot.UserID && g.BotID == bot.ID && g.SenderID == sender {
				allowed = true
				return nil
			}
		}
		return nil
	})
	return allowed
}

func (s *Service) chatWorkspaces(st *State, owner, botID, sender string, d *Device) []string {
	workspaces := []string{}
	for _, w := range d.Workspaces {
		candidate := &Task{OwnerID: owner, BotID: botID, SenderID: sender, DeviceID: d.ID, Workspace: w.Alias, Policy: "read-only"}
		if s.grant(st, candidate) {
			workspaces = append(workspaces, w.Alias)
		}
	}
	sort.Strings(workspaces)
	return workspaces
}

func (s *Service) isDeviceOnline(d *Device) bool {
	return d != nil && s.deviceValid(d) && d.Status == "online" && d.LastSeen >= s.now().Unix()-60
}

func (s *Service) authorizedDevicesSorted(st *State, bot *store.Bot, sender string) []*Device {
	devices := []*Device{}
	for _, device := range st.Devices {
		if device.BotID == bot.ID && s.deviceValid(device) && len(s.chatWorkspaces(st, bot.UserID, bot.ID, sender, device)) > 0 {
			devices = append(devices, device)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Name != devices[j].Name {
			return devices[i].Name < devices[j].Name
		}
		return devices[i].ID < devices[j].ID
	})
	return devices
}

func (s *Service) selectChatSession(st *State, bot *store.Bot, sender string, device *Device, engine, workspace string) (*Session, error) {
	var chosen *Session
	for _, v := range st.Sessions {
		if v.BotID == bot.ID && v.SenderID == sender && v.DeviceID == device.ID && v.Engine == engine && v.Workspace == workspace && (chosen == nil || v.Ordinal > chosen.Ordinal) {
			chosen = v
		}
	}
	if chosen == nil {
		if len(st.Sessions) >= 1500 {
			return nil, ErrCapacity
		}
		chosen = &Session{ID: id("S"), OwnerID: bot.UserID, BotID: bot.ID, SenderID: sender, DeviceID: device.ID, Engine: engine, Workspace: workspace}
		st.NextSession++
		chosen.Ordinal = st.NextSession
		st.Sessions[chosen.ID] = chosen
	}
	st.Selections[selectionKey(bot.ID, sender)] = chosen.ID
	return chosen, nil
}

func (s *Service) listDevicesReply(st *State, bot *store.Bot, sender string, reply func(string)) error {
	if st.ChatMenus == nil {
		st.ChatMenus = map[string]*ChatMenu{}
	}
	key := selectionKey(bot.ID, sender)
	for k, menu := range st.ChatMenus {
		if menu == nil || menu.ExpiresAt <= s.now().Unix() {
			delete(st.ChatMenus, k)
		}
	}
	if len(st.ChatMenus) >= 1500 && st.ChatMenus[key] == nil {
		return ErrCapacity
	}
	devices := s.authorizedDevicesSorted(st, bot, sender)
	menu := &ChatMenu{BotID: bot.ID, SenderID: sender, DeviceIDs: []string{}, ExpiresAt: s.now().Unix() + chatMenuLifetime}
	lines := []string{"已授权的电脑："}
	for i, device := range devices {
		menu.DeviceIDs = append(menu.DeviceIDs, device.ID)
		status := "离线"
		if s.isDeviceOnline(device) {
			status = "在线"
		}
		name := strings.NewReplacer("\r", " ", "\n", " ").Replace(device.Name)
		lines = append(lines, fmt.Sprintf("%d. %s · %s · 工作区 %s", i+1, name, status, strings.Join(s.chatWorkspaces(st, bot.UserID, bot.ID, sender, device), ", ")))
	}
	st.ChatMenus[key] = menu
	if len(devices) == 0 {
		reply("暂无已授权的绑定电脑，请先在目标电脑运行 webot-agent connect 或检查工作区授权。")
	} else {
		lines = append(lines, "直接告诉我「连接 编号/电脑名」，或者直接说出你要在电脑上执行的任务即可。")
		reply(strings.Join(lines, "\n"))
	}
	return nil
}

func (s *Service) enterDeviceSession(st *State, bot *store.Bot, sender string, device *Device, preferEngine, preferWorkspace string) (*Session, string, error) {
	if st.ChatModes == nil {
		st.ChatModes = map[string]*ChatMode{}
	}
	key := selectionKey(bot.ID, sender)
	if device == nil || device.BotID != bot.ID || !s.deviceValid(device) {
		return nil, "这台电脑已撤销或不可用，请说「查看我的电脑」重新确认。", nil
	}
	workspaces := s.chatWorkspaces(st, bot.UserID, bot.ID, sender, device)
	if len(workspaces) == 0 {
		return nil, "这台电脑的工作区授权已失效，请检查后台授权设置。", nil
	}
	if !s.isDeviceOnline(device) {
		return nil, fmt.Sprintf("电脑「%s」当前离线，请先在目标电脑启动 webot-agent。", device.Name), nil
	}
	engine := preferEngine
	if engine == "" {
		engine = device.DefaultEngine
	}
	if engine == "" {
		for _, candidate := range []string{"codex", "claude"} {
			if device.Capabilities[candidate].Available {
				engine = candidate
				break
			}
		}
	}
	if (engine != "codex" && engine != "claude") || !device.Capabilities[engine].Available {
		return nil, "目标电脑上可用的 AI 引擎（Codex / Claude）未就绪，请检查本机登录状态。", nil
	}
	workspace := preferWorkspace
	if workspace == "" {
		workspace = device.DefaultWorkspace
	}
	if !containsWorkspace(workspaces, workspace) {
		if preferWorkspace != "" {
			return nil, fmt.Sprintf("没有工作区「%s」的操作权限，可用工作区：%s。", preferWorkspace, strings.Join(workspaces, ", ")), nil
		}
		workspace = workspaces[0]
		if containsWorkspace(workspaces, "project") {
			workspace = "project"
		}
	}
	if len(st.ChatModes) >= 1500 && st.ChatModes[key] == nil {
		return nil, "", ErrCapacity
	}
	session, err := s.selectChatSession(st, bot, sender, device, engine, workspace)
	if err != nil {
		return nil, "", err
	}
	st.ChatModes[key] = &ChatMode{BotID: bot.ID, SenderID: sender, SessionID: session.ID}
	return session, "", nil
}

func (s *Service) resolveConnectTarget(st *State, bot *store.Bot, sender, target string) (*Device, string) {
	key := selectionKey(bot.ID, sender)
	if target != "" {
		// 1. Numeric selection from recent ChatMenu snapshot
		if num, err := strconv.Atoi(target); err == nil {
			menu := st.ChatMenus[key]
			if menu == nil || menu.BotID != bot.ID || menu.SenderID != sender || menu.ExpiresAt <= s.now().Unix() {
				return nil, "电脑编号列表已过期，请先说「查看我的电脑」。"
			}
			if num < 1 || num > len(menu.DeviceIDs) {
				return nil, "电脑编号无效，请说「查看我的电脑」核对编号。"
			}
			dev := st.Devices[menu.DeviceIDs[num-1]]
			if dev == nil || dev.BotID != bot.ID || !s.deviceValid(dev) {
				return nil, "该编号对应的电脑已撤销或不可用，请重新说「查看我的电脑」。"
			}
			return dev, ""
		}
		// 2. Match by exact ID or name (case-insensitive)
		devices := s.authorizedDevicesSorted(st, bot, sender)
		var matches []*Device
		lowerTarget := strings.ToLower(target)
		for _, d := range devices {
			if strings.EqualFold(d.ID, target) || strings.EqualFold(d.Name, target) {
				return d, ""
			}
			if strings.Contains(strings.ToLower(d.Name), lowerTarget) {
				matches = append(matches, d)
			}
		}
		if len(matches) == 1 {
			return matches[0], ""
		}
		if len(matches) > 1 {
			return nil, "匹配到多台电脑，请说更具体的电脑名称，或先说「查看我的电脑」按编号选择。"
		}
		return nil, fmt.Sprintf("未找到名为「%s」的已授权电脑，请说「查看我的电脑」确认。", target)
	}

	// Empty target ("连接电脑"): pick the sole online authorized device if unambiguous
	online := s.onlineAuthorizedDevices(st, bot, sender)
	if len(online) == 1 {
		return online[0], ""
	}
	if len(online) == 0 {
		return nil, "暂无在线的已授权电脑，请先在目标电脑运行 webot-agent connect。"
	}
	return nil, ""
}

func (s *Service) onlineAuthorizedDevices(st *State, bot *store.Bot, sender string) []*Device {
	var online []*Device
	for _, d := range s.authorizedDevicesSorted(st, bot, sender) {
		if s.isDeviceOnline(d) {
			online = append(online, d)
		}
	}
	return online
}

// autoPickOnlineDevice selects an unambiguous online authorized device for 1-step
// natural task execution, returning (device, onlineList).
func (s *Service) autoPickOnlineDevice(st *State, bot *store.Bot, sender, content string) (*Device, []*Device) {
	online := s.onlineAuthorizedDevices(st, bot, sender)
	if len(online) <= 1 {
		if len(online) == 1 {
			return online[0], online
		}
		return nil, nil
	}
	lower := strings.ToLower(content)
	var mentioned []*Device
	for _, d := range online {
		if d.Name != "" && strings.Contains(lower, strings.ToLower(d.Name)) {
			mentioned = append(mentioned, d)
		}
	}
	if len(mentioned) == 1 {
		return mentioned[0], online
	}
	return nil, online
}

func containsWorkspace(workspaces []string, workspace string) bool {
	for _, candidate := range workspaces {
		if candidate == workspace {
			return true
		}
	}
	return false
}
