package corpus

import (
	"encoding/json"
	"fmt"
	"strings"
)

// O is a JSON object of a transcript line.
type O = map[string]any

// Branch is the branch every tree works on.
const Branch = "issue-42-fix-the-thing"

// TS is a stamp minute minutes after 10:00 on 2026-10-18, UTC.
func TS(minute int) string {
	return fmt.Sprintf("2026-10-18T%02d:%02d:00.000Z", 10+minute/60, minute%60)
}

// Usage is a message's usage, with an advisor iteration when adv is set.
func Usage(input, read, output int, adv ...int) O {
	its := []any{O{"type": "message", "input_tokens": input, "cache_read_input_tokens": read,
		"cache_creation_input_tokens": 0, "output_tokens": output}}
	if len(adv) == 2 {
		its = append(its, O{"type": "advisor_message", "model": "claude-fable-5-1", "input_tokens": adv[0],
			"output_tokens": adv[1], "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0})
	}
	return O{"input_tokens": input, "cache_read_input_tokens": read, "cache_creation_input_tokens": 3,
		"output_tokens": output, "iterations": its}
}

// Asst is an assistant line on branch.
func Asst(minute int, id, branch, model string, usage O, content ...any) O {
	if content == nil {
		content = []any{}
	}
	return O{"type": "assistant", "timestamp": TS(minute), "gitBranch": branch,
		"message": O{"id": id, "model": model, "usage": usage, "content": content}}
}

// User is a user line.
func User(minute int, text, branch string) O {
	return O{"type": "user", "timestamp": TS(minute), "gitBranch": branch, "message": O{"content": text}}
}

// Call is a tool_use block.
func Call(id, name string, input O) O {
	return O{"type": "tool_use", "id": id, "name": name, "input": input}
}

// Bash is a Bash tool_use block.
func Bash(id, command string) O { return Call(id, "Bash", O{"command": command}) }

// Spawn is an Agent tool_use block.
func Spawn(id, prompt string) O { return Call(id, "Agent", O{"prompt": prompt}) }

// Text is a text block.
func Text(text string) O { return O{"type": "text", "text": text} }

// Lines is the rows as JSON lines; a string row is written as is.
func Lines(rows ...any) string {
	var sb strings.Builder
	for _, r := range rows {
		if s, ok := r.(string); ok {
			sb.WriteString(s)
			continue
		}
		enc := json.NewEncoder(&sb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(r); err != nil {
			panic(err)
		}
	}
	return sb.String()
}

// JSON is v as compact JSON, without HTML escaping.
func JSON(v any) string {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSuffix(sb.String(), "\n")
}
