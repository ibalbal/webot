package automation

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/openilink/openilink-hub/internal/store"
)

// WorkflowInput is assembled by the trigger adapter. The caller matches a
// private message once and passes the extracted query into the interpreter.
type WorkflowInput struct {
	Text, Query, Sender string
	Payload             map[string]any
}

type WorkflowResult struct {
	Steps  []store.WorkflowStep `json:"steps"`
	Status string               `json:"status"`
	Detail string               `json:"detail,omitempty"`
}

// The simulator and live worker share the interpreter but supply different
// effects. Hook errors must be safe to display; Trace must redact private
// fields before persistence. A failed trace must prevent further effects.
type WorkflowHooks struct {
	Call  func(ctx context.Context, n store.WorkflowNode, query string) (output map[string]any, code int, err error)
	Send  func(ctx context.Context, n store.WorkflowNode, content string) (jobID string, err error)
	Wait  func(ctx context.Context, seconds int) error
	Trace func(step store.WorkflowStep) error
}

// RunWorkflow executes a single path. Validation covers even branches that
// this run won't take, so no side effects precede discovery of an invalid graph.
func RunWorkflow(ctx context.Context, g store.WorkflowGraph, input WorkflowInput, hooks WorkflowHooks) WorkflowResult {
	g.Nodes = slices.Clone(g.Nodes) // normalization must not alter a shared published graph
	plan, err := planWorkflow(&g, true)
	if err != nil {
		return WorkflowResult{Status: "failed", Detail: err.Error()}
	}
	outputs := make(map[string]any)
	data := map[string]any{"text": input.Text, "query": input.Query, "sender_id": input.Sender, "payload": input.Payload, "nodes": outputs}
	result := WorkflowResult{Status: "succeeded"}
	for id := plan.start.ID; id != ""; {
		if ctx.Err() != nil {
			result.Status, result.Detail = "unknown", "执行已中断，请先核对已完成的步骤"
			break
		}
		n := plan.nodes[id]
		step := store.WorkflowStep{NodeID: id, Type: n.Type, Label: n.Label, Status: "succeeded"}
		started := time.Now()
		err := plan.execute(ctx, hooks, n, data, &step)
		step.DurationMS = time.Since(started).Milliseconds()
		if err != nil {
			step.Status, step.Detail = "failed", err.Error()
			switch {
			case ctx.Err() != nil || errors.Is(err, context.Canceled):
				step.Port = ""
				result.Status, result.Detail = "unknown", "执行已中断，请先核对已完成的步骤"
				step.Detail = result.Detail
			case step.Port == "error" && plan.links[id]["error"] != "":
				// Preserve the failing step while continuing its recovery branch.
			default:
				step.Port = ""
				result.Status, result.Detail = "failed", step.Detail
			}
		} else if step.Port == "" && plan.links[id]["next"] != "" {
			step.Port = "next"
		}
		result.Steps = append(result.Steps, step)
		if hooks.Trace != nil {
			if err := hooks.Trace(step); err != nil {
				result.Status, result.Detail = "unknown", "无法保存步骤记录，已停止后续执行，请先核对已完成的步骤"
				break
			}
		}
		if result.Status != "succeeded" {
			break
		}
		if step.Output != nil && step.Status == "succeeded" {
			outputs[id] = step.Output
		}
		id = plan.links[id][step.Port]
	}
	return result
}

func (p *workflowPlan) execute(ctx context.Context, hooks WorkflowHooks, n store.WorkflowNode, data map[string]any, step *store.WorkflowStep) error {
	text, err := render(p.templates[n.ID], &Input{Response: data}, true)
	if err != nil {
		return err
	}
	switch n.Type {
	case "message":
		step.Input = map[string]any{"text": data["text"], "sender_id": data["sender_id"]}
		step.Output = map[string]any{"query": data["query"]}
	case "webhook":
		step.Input = map[string]any{"payload": data["payload"]}
	case "schedule":
		step.Input = map[string]any{"at": n.At, "timezone": n.Timezone}
	case "set":
		step.Output = map[string]any{"value": text}
	case "condition":
		actual, _ := scalar(lookup(data, n.Field))
		step.Input = map[string]any{"field": n.Field, "actual": actual, "operator": n.Operator, "value": n.Value}
		matched := condition(store.RuleConfig{Field: n.Field, Operator: n.Operator, Value: n.Value}, data)
		step.Output = map[string]any{"matched": matched}
		step.Port = "no"
		if matched {
			step.Port = "yes"
		}
	case "delay":
		step.Input = map[string]any{"seconds": n.Seconds}
		if hooks.Wait == nil {
			return errors.New("缺少延时处理器")
		}
		return hooks.Wait(ctx, n.Seconds)
	case "http", "ai", "skill":
		if hooks.Call == nil {
			return errors.New("缺少节点调用处理器")
		}
		if strings.TrimSpace(n.Template) == "" {
			text, _ = data["query"].(string)
		}
		step.Input = map[string]any{"query": text}
		output, code, err := hooks.Call(ctx, n, text)
		step.HTTPStatus = code
		if err == nil && code != 0 && (code < 200 || code >= 300) {
			err = errors.New("节点调用返回非 2xx 状态")
		}
		if err == nil && output == nil {
			err = errors.New("节点未返回有效的结果")
		}
		if err != nil {
			step.Port = "error"
			return err
		}
		step.Output = output
	case "owner", "reply":
		if hooks.Send == nil {
			return errors.New("缺少发送处理器")
		}
		step.Input = map[string]any{"target": n.Type}
		step.Content = text
		job, err := hooks.Send(ctx, n, text)
		if err != nil {
			return err
		}
		if job != "" {
			step.JobID, step.Status = job, "queued"
		}
	case "end":
		// Explicit terminal, also usable to end a branch without sending.
	default:
		return errors.New("无法执行未知节点")
	}
	return nil
}
