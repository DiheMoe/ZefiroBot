package claude

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
	"github.com/DiheMoe/ZefiroBot/internal/runner"
)

type toolUse struct {
	name  string
	input json.RawMessage
}

// 按先后取第一个有值的，所以越能说明这次调用在做什么的字段要排得越前。
var detailKeys = []string{"command", "file_path", "pattern", "path", "url", "query", "description", "prompt", "subject", "skill"}

func (t toolUse) detail() string {
	var input map[string]json.RawMessage
	if json.Unmarshal(t.input, &input) != nil {
		return ""
	}
	for _, key := range detailKeys {
		var value string
		if json.Unmarshal(input[key], &value) == nil && value != "" {
			return strings.Join(strings.Fields(value), " ")
		}
	}
	return ""
}

// TaskCreate 的参数里没有任务的编号，编号在工具的结果里，这里按 Claude Code 的做法从 1 开始数。
type todoList struct {
	entries []todoEntry
	created int
}

type todoEntry struct {
	id   string
	todo runner.Todo
}

func (l *todoList) apply(t toolUse) bool {
	switch t.name {
	case "TodoWrite":
		var input struct {
			Todos []struct {
				Content string `json:"content"`
				Status  string `json:"status"`
			} `json:"todos"`
		}
		if json.Unmarshal(t.input, &input) != nil {
			return false
		}
		l.entries = l.entries[:0]
		for _, todo := range input.Todos {
			if len(l.entries) == runner.MaxTodos {
				break
			}
			if todo.Status == "deleted" {
				continue
			}
			l.entries = append(l.entries, todoEntry{todo: runner.Todo{Text: truncate.Runes(todo.Content, runner.MaxTodoRunes), State: todoState(todo.Status)}})
		}
	case "TaskCreate":
		var input struct {
			Subject string `json:"subject"`
		}
		if json.Unmarshal(t.input, &input) != nil {
			return false
		}
		l.created++
		if len(l.entries) == runner.MaxTodos {
			return false
		}
		l.entries = append(l.entries, todoEntry{id: strconv.Itoa(l.created), todo: runner.Todo{Text: truncate.Runes(input.Subject, runner.MaxTodoRunes)}})
	case "TaskUpdate":
		var input struct {
			TaskID  string `json:"taskId"`
			Status  string `json:"status"`
			Subject string `json:"subject"`
		}
		if json.Unmarshal(t.input, &input) != nil || input.TaskID == "" {
			return false
		}
		for i := range l.entries {
			entry := &l.entries[i]
			switch {
			case entry.id != input.TaskID:
				continue
			case input.Status == "deleted":
				l.entries = append(l.entries[:i], l.entries[i+1:]...)
				return true
			}
			if input.Status != "" {
				entry.todo.State = todoState(input.Status)
			}
			if input.Subject != "" {
				entry.todo.Text = truncate.Runes(input.Subject, runner.MaxTodoRunes)
			}
			return true
		}
		return false
	default:
		return false
	}
	return true
}

func todoState(s string) runner.TodoState {
	switch s {
	case "in_progress":
		return runner.TodoInProgress
	case "completed":
		return runner.TodoCompleted
	}
	return runner.TodoPending
}

func (l *todoList) list() []runner.Todo {
	todos := make([]runner.Todo, len(l.entries))
	for i, entry := range l.entries {
		todos[i] = entry.todo
	}
	return todos
}
