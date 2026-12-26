// Package automation validates and evaluates message rules without performing I/O.
package automation

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openilink/openilink-hub/internal/safehttp"
	"github.com/openilink/openilink-hub/internal/store"
)

const maxContent = 4000

type Input struct {
	Text, Sender, Query string
	Response            map[string]any
	Failed              bool
}

type Result struct {
	Branch, Target, Content string
}

// Normalize also drops inactive parameters so changing a rule's mode cannot
// leave a previous endpoint's fields or unused actions in the saved rule.
func Normalize(c *store.RuleConfig) error {
	c.Name = strings.TrimSpace(c.Name)
	c.Keyword = strings.TrimSpace(c.Keyword)
	c.Match = strings.TrimSpace(c.Match)
	c.URL = strings.TrimSpace(c.URL)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > 80 {
		return errors.New("规则名称须为 1 至 80 个字符")
	}
	if c.Priority < 0 || c.Priority > 999 {
		return errors.New("优先级须为 0 至 999 之间的整数")
	}
	if c.Keyword == "" || utf8.RuneCountInString(c.Keyword) > 100 {
		return errors.New("关键词须为 1 至 100 个字符")
	}
	switch c.Match {
	case "exact", "prefix", "contains":
	default:
		return errors.New("请选择有效的消息匹配方式")
	}
	if c.URL != "" && !validEndpoint(c.URL) {
		return errors.New("请填写不含账号密码和片段的公网 HTTPS 接口地址")
	}
	c.Operator = strings.TrimSpace(c.Operator)
	c.Field = strings.TrimSpace(c.Field)
	c.Value = strings.TrimSpace(c.Value)
	if c.URL == "" {
		c.Operator = "success"
		c.OnError = store.RuleAction{}
	}
	switch c.Operator {
	case "", "success":
		c.Operator, c.Field, c.Value = "success", "", ""
		c.Else = store.RuleAction{}
	case "eq", "neq", "contains", "exists", "gt", "lt":
		if !validPath(c.Field) {
			return errors.New("请填写有效的响应字段路径，例如 data.status")
		}
		if c.Operator == "exists" {
			c.Value = ""
		} else if c.Value == "" || utf8.RuneCountInString(c.Value) > 1024 {
			return errors.New("比较值须为 1 至 1024 个字符")
		}
		if (c.Operator == "gt" || c.Operator == "lt") && decimal(c.Value) == nil {
			return errors.New("数值比较需要有效的 JSON 数字")
		}
	default:
		return errors.New("请选择有效的判断条件")
	}
	if err := normalizeAction(&c.Then, false, c.URL != ""); err != nil {
		return fmt.Errorf("条件满足时的动作无效，%w", err)
	}
	if err := normalizeAction(&c.Else, true, true); err != nil {
		return fmt.Errorf("条件不满足时的动作无效，%w", err)
	}
	if err := normalizeAction(&c.OnError, true, false); err != nil {
		return fmt.Errorf("接口失败时的动作无效，%w", err)
	}
	return nil
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || strings.Contains(raw, "#") ||
		strings.HasSuffix(u.Host, ":") || safehttp.ValidateURL(u) != nil {
		return false
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		return err == nil && port > 0
	}
	return true
}

func normalizeAction(a *store.RuleAction, optional, allowResponse bool) error {
	a.Target = strings.TrimSpace(a.Target)
	switch a.Target {
	case "", "none":
		if !optional {
			return errors.New("请选择回复访客或通知号主")
		}
		*a = store.RuleAction{Target: "none"}
		return nil
	case "reply", "owner":
		if strings.TrimSpace(a.Template) == "" || utf8.RuneCountInString(a.Template) > maxContent {
			return errors.New("消息模板须为 1 至 4000 个字符")
		}
		_, err := render(a.Template, nil, allowResponse)
		return err
	default:
		return errors.New("请选择有效的发送对象")
	}
}

// Match returns the remainder of a prefix command, or the whole trimmed
// message for the other two modes. Only the surrounding whitespace is ignored.
func Match(c store.RuleConfig, text string) (query string, matched bool) {
	text = strings.TrimSpace(text)
	keyword := strings.TrimSpace(c.Keyword)
	if keyword == "" {
		return "", false
	}
	switch c.Match {
	case "exact":
		if text == keyword {
			return text, true
		}
	case "prefix":
		if rest, ok := strings.CutPrefix(text, keyword); ok {
			return strings.TrimSpace(rest), true
		}
	case "contains":
		if strings.Contains(text, keyword) {
			return text, true
		}
	}
	return "", false
}

// Evaluate selects exactly one action for a matched, normalized rule.
// Failed is reserved for an unsuccessful HTTP call, not a false condition.
func Evaluate(c store.RuleConfig, input Input) (Result, error) {
	action, branch := c.Then, "then"
	if c.URL != "" {
		if input.Failed {
			action, branch = c.OnError, "error"
		} else if c.Operator != "success" && !condition(c, input.Response) {
			action, branch = c.Else, "else"
		}
	}
	result := Result{Branch: branch, Target: action.Target}
	if action.Target == "none" {
		return result, nil
	}
	content, err := render(action.Template, &input, c.URL != "" && branch != "error")
	result.Content = content
	return result, err
}

var pathPattern = regexp.MustCompile(`^[\pL\pN_-]+(?:\.[\pL\pN_-]+)*$`)

func validPath(path string) bool {
	return utf8.RuneCountInString(path) <= 256 && pathPattern.MatchString(path)
}

func lookup(data map[string]any, path string) any {
	var value any = data
	for part := range strings.SplitSeq(path, ".") {
		obj, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = obj[part]
	}
	return value
}

// Only render scalar response values. Objects, arrays and null never match,
// including for inequality, which must not treat an absent field as success.
func scalar(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case bool:
		return strconv.FormatBool(v), true
	case json.Number, float64, float32, int, int64, uint64:
		raw, err := json.Marshal(v)
		return string(raw), err == nil
	}
	return "", false
}

func condition(c store.RuleConfig, data map[string]any) bool {
	value := lookup(data, c.Field)
	actual, ok := scalar(value)
	if !ok {
		return false
	}
	if c.Operator == "exists" {
		return true
	}
	switch value.(type) {
	case string:
		switch c.Operator {
		case "contains":
			return strings.Contains(actual, c.Value)
		case "eq":
			return actual == c.Value
		case "neq":
			return actual != c.Value
		}
	case bool:
		if c.Value == "true" || c.Value == "false" {
			return c.Operator == "eq" && actual == c.Value || c.Operator == "neq" && actual != c.Value
		}
	default:
		a, b := decimal(actual), decimal(c.Value)
		if a == nil || b == nil {
			return false
		}
		switch c.Operator {
		case "eq":
			return a.Cmp(b) == 0
		case "neq":
			return a.Cmp(b) != 0
		case "gt":
			return a.Cmp(b) > 0
		case "lt":
			return a.Cmp(b) < 0
		}
	}
	return false
}

// Avoid rounding large JSON integers to float64. Cap both the mantissa and
// exponent before asking math/big to allocate space for a decimal fraction.
func decimal(s string) *big.Rat {
	if len(s) == 0 || len(s) > 1024 || (s[0] != '-' && (s[0] < '0' || s[0] > '9')) || !json.Valid([]byte(s)) {
		return nil
	}
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		e, err := strconv.Atoi(s[i+1:])
		if err != nil || e < -1024 || e > 1024 {
			return nil
		}
	}
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil
	}
	return n
}

// A nil input checks the syntax at save time. Render only walks the original
// template, so braces supplied by the sender or endpoint stay literal.
func render(template string, in *Input, allowResponse bool) (string, error) {
	var out strings.Builder
	for {
		literal, rest, found := strings.Cut(template, "{{")
		if strings.Contains(literal, "}}") {
			return "", errors.New("请检查模板变量的双花括号是否配对")
		}
		out.WriteString(literal)
		if !found {
			break
		}
		token, tail, closed := strings.Cut(rest, "}}")
		if !closed || strings.HasPrefix(tail, "}") {
			return "", errors.New("请检查模板变量的双花括号是否配对")
		}
		template = tail
		token = strings.TrimSpace(token)
		var value string
		switch token {
		case "text", "query", "sender_id":
			if in != nil {
				switch token {
				case "text":
					value = in.Text
				case "query":
					value = in.Query
				case "sender_id":
					value = in.Sender
				}
			}
		default:
			path, ok := strings.CutPrefix(token, "response.")
			if !ok || !validPath(path) {
				return "", errors.New("模板包含不支持的变量，请检查变量名和响应字段路径")
			}
			if !allowResponse {
				return "", errors.New("此动作不能引用接口响应字段")
			}
			if in != nil {
				value, _ = scalar(lookup(in.Response, path))
			}
		}
		if in != nil {
			if out.Len()+len(value) > maxContent*utf8.UTFMax {
				return "", errors.New("生成的消息超过 4000 个字符")
			}
			if strings.TrimSpace(value) == "" {
				return "", errors.New("模板变量为空、缺失或不是标量，未发送消息")
			}
			out.WriteString(value)
		}
	}
	if utf8.RuneCountInString(out.String()) > maxContent {
		return "", errors.New("生成的消息超过 4000 个字符")
	}
	return out.String(), nil
}
