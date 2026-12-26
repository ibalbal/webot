package automation

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openilink/openilink-hub/internal/store"
)

const maxWorkflowNodes = 32

var workflowID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,31}$`)

func isTrigger(kind string) bool {
	return kind == "message" || kind == "schedule" || kind == "webhook"
}

// WorkflowTrigger returns the single entry point of a validated graph.
func WorkflowTrigger(g store.WorkflowGraph) store.WorkflowNode {
	for _, n := range g.Nodes {
		if isTrigger(n.Type) {
			return n
		}
	}
	return store.WorkflowNode{}
}

func MatchWorkflow(g store.WorkflowGraph, text string) (string, bool) {
	n := WorkflowTrigger(g)
	text = strings.TrimSpace(text)
	if n.Type != "message" || text == "" || utf8.RuneCountInString(text) > maxContent {
		return "", false
	}
	if n.Match == "any" {
		return text, true
	}
	return Match(store.RuleConfig{Match: n.Match, Keyword: n.Keyword}, text)
}

type workflowPlan struct {
	start     store.WorkflowNode
	nodes     map[string]store.WorkflowNode
	links     map[string]map[string]string
	templates map[string]string
}

// Drafts may have missing links, empty fields and unfinished expressions.
// Build the full execution plan before the first external action.
func ValidateWorkflow(g *store.WorkflowGraph, strict bool) error {
	if g == nil {
		return errors.New("缺少工作流")
	}
	_, err := planWorkflow(g, strict)
	return err
}

func planWorkflow(g *store.WorkflowGraph, strict bool) (*workflowPlan, error) {
	g.Name = strings.TrimSpace(g.Name)
	if (strict && g.Name == "") || utf8.RuneCountInString(g.Name) > 80 {
		return nil, errors.New("工作流名称须为 1 至 80 个字符")
	}
	if g.Priority < 0 || g.Priority > 999 {
		return nil, errors.New("优先级须为 0 至 999 之间的整数")
	}
	if len(g.Nodes) > maxWorkflowNodes || len(g.Edges) > maxWorkflowNodes*2 {
		return nil, errors.New("每个工作流最多 32 个节点和 64 条连线")
	}
	p := &workflowPlan{
		nodes: make(map[string]store.WorkflowNode), links: make(map[string]map[string]string),
		templates: make(map[string]string),
	}
	totalDelay := 0
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if !workflowID.MatchString(n.ID) || p.nodes[n.ID].ID != "" {
			return nil, errors.New("节点 ID 须唯一，以英文字母开头，最多 32 位，仅含字母、数字或下划线")
		}
		if err := normalizeWorkflowNode(n, strict); err != nil {
			return nil, fmt.Errorf("节点 %s，%w", n.ID, err)
		}
		if isTrigger(n.Type) {
			if p.start.ID != "" {
				return nil, errors.New("一个工作流只能有一个触发节点")
			}
			p.start = *n
		}
		if n.Type == "delay" {
			totalDelay += n.Seconds
		}
		p.nodes[n.ID] = *n
		p.links[n.ID] = make(map[string]string)
	}
	if totalDelay > 120 {
		return nil, errors.New("所有延时节点合计不能超过 120 秒")
	}
	incoming := make(map[string]int)
	for _, e := range g.Edges {
		src, dst := p.nodes[e.From], p.nodes[e.To]
		if src.ID == "" || dst.ID == "" || isTrigger(dst.Type) || e.From == e.To {
			return nil, errors.New("连线节点不存在、连接自身或指向了触发节点")
		}
		if !validWorkflowPort(src.Type, e.Port) || p.links[e.From][e.Port] != "" {
			return nil, fmt.Errorf("节点 %s 的输出端口无效或重复连接", e.From)
		}
		p.links[e.From][e.Port] = e.To
		incoming[e.To]++
	}
	if !strict {
		return p, nil
	}
	if p.start.ID == "" {
		return nil, errors.New("请添加一个消息、定时或 Webhook 触发节点")
	}
	if err := p.checkPaths(incoming); err != nil {
		return nil, err
	}
	return p, nil
}

func normalizeWorkflowNode(n *store.WorkflowNode, strict bool) error {
	n.Label = strings.TrimSpace(n.Label)
	n.Keyword = strings.TrimSpace(n.Keyword)
	n.URL = strings.TrimSpace(n.URL)
	n.Field = strings.TrimSpace(n.Field)
	n.Value = strings.TrimSpace(n.Value)
	n.SkillID = strings.TrimSpace(n.SkillID)
	if len(n.Type) > 16 || !isCanvasCoord(n.X) || !isCanvasCoord(n.Y) || utf8.RuneCountInString(n.Label) > 80 ||
		len(n.Match) > 16 || utf8.RuneCountInString(n.Keyword) > 100 || len(n.URL) > 2048 ||
		utf8.RuneCountInString(n.Field) > 256 || len(n.Operator) > 16 || utf8.RuneCountInString(n.Value) > 1024 ||
		utf8.RuneCountInString(n.Template) > maxContent || len(n.SkillID) > 128 || len(n.At) > 5 ||
		len(n.Timezone) > 100 || n.Seconds < 0 || n.Seconds > 60 {
		return errors.New("节点设置超出范围，请检查名称、坐标、关键词、模板和延时")
	}
	if n.Secret != "" || n.ClearSecret {
		return errors.New("工作流图不能包含明文令牌或令牌操作")
	}
	if n.Type != "http" && (n.URL != "" || n.HasSecret) {
		return errors.New("只有 HTTP 请求节点可以设置接口地址和令牌")
	}
	switch n.Type {
	case "message":
		switch n.Match {
		case "":
			if strict {
				return errors.New("请选择匹配方式")
			}
		case "any":
			n.Keyword = ""
		case "exact", "prefix", "contains":
			if strict && n.Keyword == "" {
				return errors.New("请填写匹配关键词")
			}
		default:
			return errors.New("不支持的匹配方式")
		}
	case "schedule":
		if strict {
			if _, err := time.Parse("15:04", n.At); len(n.At) != 5 || err != nil {
				return errors.New("请按 HH:MM 填写每天触发的时间")
			}
			if n.Timezone == "" || n.Timezone == "Local" {
				return errors.New("请指定有效的 IANA 时区")
			}
			if _, err := time.LoadLocation(n.Timezone); err != nil {
				return errors.New("请指定有效的 IANA 时区")
			}
		}
	case "http":
		if (strict || n.URL != "") && !validEndpoint(n.URL) {
			return errors.New("请填写不含账号密码和片段的公网 HTTPS 接口地址")
		}
	case "condition":
		switch n.Operator {
		case "":
			if strict {
				return errors.New("请选择判断条件")
			}
		case "exists":
			n.Value = ""
		case "eq", "neq", "contains", "gt", "lt":
			if strict && n.Value == "" {
				return errors.New("请填写比较值")
			}
			if strict && (n.Operator == "gt" || n.Operator == "lt") && decimal(n.Value) == nil {
				return errors.New("数值比较需要有效的 JSON 数字")
			}
		default:
			return errors.New("不支持的判断条件")
		}
	case "skill":
		if strict && n.SkillID == "" {
			return errors.New("请选择要调用的技能")
		}
	case "ai", "set", "reply", "owner":
		if strict && strings.TrimSpace(n.Template) == "" {
			return errors.New("请填写模板内容")
		}
	case "delay":
		if strict && n.Seconds < 1 {
			return errors.New("延时须为 1 至 60 秒")
		}
	case "webhook", "end":
	default:
		return errors.New("不支持的节点类型")
	}
	return nil
}

func isCanvasCoord(x float64) bool {
	return !math.IsNaN(x) && math.Abs(x) <= 1e6
}

func validWorkflowPort(kind, port string) bool {
	switch kind {
	case "end":
		return false
	case "condition":
		return port == "yes" || port == "no"
	case "http", "ai", "skill":
		return port == "next" || port == "error"
	}
	return port == "next"
}

// Only expose outputs available along every path to this node. In particular,
// an HTTP error edge never produces a successful response, even after a join.
func (p *workflowPlan) checkPaths(incoming map[string]int) error {
	available := map[string]map[string]bool{p.start.ID: {}}
	queue := []string{p.start.ID}
	visited := 0
	for len(queue) != 0 {
		id := queue[0]
		queue = queue[1:]
		visited++
		n := p.nodes[id]
		if err := p.checkNode(n, available[id]); err != nil {
			return fmt.Errorf("节点 %s，%w", id, err)
		}
		for port, dst := range p.links[id] {
			out := maps.Clone(available[id])
			if port == "next" && (n.Type == "http" || n.Type == "ai" || n.Type == "set" || n.Type == "skill") {
				out[id] = true
			}
			if prev, ok := available[dst]; ok {
				for k := range prev {
					if !out[k] {
						delete(prev, k)
					}
				}
			} else {
				available[dst] = out
			}
			incoming[dst]--
			if incoming[dst] == 0 {
				queue = append(queue, dst)
			}
		}
	}
	if visited != len(p.nodes) {
		return errors.New("工作流存在循环或无法从触发节点到达的节点")
	}
	return nil
}

func (p *workflowPlan) checkNode(n store.WorkflowNode, available map[string]bool) error {
	links := p.links[n.ID]
	if p.start.Type != "message" && (n.Type == "reply" || n.Type == "skill") {
		return errors.New("只有私聊消息触发的工作流能回复访客或调用技能")
	}
	if n.Type == "condition" {
		if links["yes"] == "" || links["no"] == "" {
			return errors.New("请连接条件成立与不成立两个分支")
		}
		if !p.validRef(n.Field, available) {
			return errors.New("请填写有效的输入字段或上游节点字段路径")
		}
	} else if n.Type != "end" && n.Type != "reply" && n.Type != "owner" && links["next"] == "" {
		return errors.New("请连接下一步")
	}
	switch n.Type {
	case "http", "ai", "skill", "set", "reply", "owner":
		// Translate the workflow namespace once, then reuse the same single-pass,
		// size-limited renderer as simple rules. Never interpolate returned values twice.
		var compiled strings.Builder
		for rest := n.Template; ; {
			literal, raw, ok := strings.Cut(rest, "{{")
			compiled.WriteString(literal)
			if !ok {
				break
			}
			token, tail, closed := strings.Cut(raw, "}}")
			token = strings.TrimSpace(token)
			if !closed || !p.validRef(token, available) {
				return errors.New("模板变量无效，请检查字段路径和上游节点是否在所有分支可用")
			}
			compiled.WriteString("{{response." + token + "}}")
			rest = tail
		}
		p.templates[n.ID] = compiled.String()
		if _, err := render(compiled.String(), nil, true); err != nil {
			return err
		}
	}
	return nil
}

func (p *workflowPlan) validRef(path string, available map[string]bool) bool {
	if !validPath(path) {
		return false
	}
	switch path {
	case "text", "query", "sender_id":
		return p.start.Type == "message"
	}
	if strings.HasPrefix(path, "payload.") {
		return p.start.Type == "webhook"
	}
	parts := strings.SplitN(path, ".", 3)
	return len(parts) == 3 && parts[0] == "nodes" && available[parts[1]] &&
		(p.nodes[parts[1]].Type == "http" || parts[2] == "value")
}
