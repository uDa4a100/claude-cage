package chatlog

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type Entry struct {
	Role string
	Text string
	TS   string
}

// Tail reads the last maxBytes of a JSONL chat log and returns parsed entries.
// Unparseable lines are kept as plain "log" entries so context is never lost.
func Tail(path string, maxBytes int64) ([]Entry, error) {
	if path == "" {
		return nil, fmt.Errorf("chat log path is empty")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := int64(0)
	if st.Size() > maxBytes {
		start = st.Size() - maxBytes
	}
	if _, err := f.Seek(start, 0); err != nil {
		return nil, err
	}
	buf := make([]byte, st.Size()-start)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return nil, err
	}
	text := strings.TrimPrefix(string(buf[:n]), "\ufeff")
	lines := strings.Split(text, "\n")

	out := make([]Entry, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimPrefix(strings.TrimSpace(line), "\ufeff")
		if line == "" {
			continue
		}
		if e, ok := ParseLine(line); ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func ParseLine(line string) (Entry, bool) {
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return Entry{Role: "log", Text: line}, true
	}
	role := ""
	for _, k := range []string{"role", "type", "who", "author"} {
		if v, ok := m[k].(string); ok && v != "" {
			role = v
			break
		}
	}
	text := ""
	for _, k := range []string{"text", "msg", "message", "content", "body"} {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				text = v
			}
		case []any:
			var parts []string
			for _, it := range v {
				if bm, ok := it.(map[string]any); ok {
					if s, ok := bm["text"].(string); ok {
						parts = append(parts, s)
					}
				}
			}
			if len(parts) > 0 {
				text = strings.Join(parts, "\n")
			}
		}
		if text != "" {
			break
		}
	}
	ts := ""
	for _, k := range []string{"ts", "time", "timestamp", "at"} {
		if v, ok := m[k].(string); ok {
			ts = v
			break
		}
	}
	if text == "" {
		return Entry{}, false
	}
	if role == "" {
		role = "msg"
	}
	return Entry{Role: role, Text: text, TS: ts}, true
}

const DefaultTemplate = `Продолжаем работу в новой сессии. Контекст из чат-лога (последние сообщения):

{{context}}

Продолжай с того места, где остановились. Не повторяй уже сделанное, проверь состояние файлов на диске.`

// BuildResume renders a compact resume prompt from the tail of the log.
func BuildResume(entries []Entry, tailN, maxChars int, template string) string {
	if tailN > 0 && len(entries) > tailN {
		entries = entries[len(entries)-tailN:]
	}
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "%s: %s\n", e.Role, strings.TrimSpace(e.Text))
	}
	body := strings.TrimSpace(b.String())
	if maxChars > 0 && len(body) > maxChars {
		body = "…" + body[len(body)-maxChars:]
	}
	if template == "" {
		template = DefaultTemplate
	}
	return strings.ReplaceAll(template, "{{context}}", body)
}
