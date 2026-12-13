package chatlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseLineOpenCodeStyle(t *testing.T) {
	e, ok := ParseLine(`{"ts":"2026-12-13T06:00:00Z","role":"user","text":"продолжай проект"}`)
	if !ok || e.Role != "user" || e.Text != "продолжай проект" {
		t.Fatalf("parse failed: %+v ok=%v", e, ok)
	}
}

func TestParseLineContentBlocks(t *testing.T) {
	e, ok := ParseLine(`{"role":"assistant","content":[{"type":"text","text":"готово"}]}`)
	if !ok || e.Text != "готово" {
		t.Fatalf("parse failed: %+v ok=%v", e, ok)
	}
}

func TestTailAndResume(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "chat.jsonl")
	lines := []string{
		`{"role":"user","text":"первый"}`,
		`not json at all`,
		`{"role":"assistant","text":"второй"}`,
		`{"role":"user","text":"третий"}`,
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	es, err := Tail(p, 64*1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 4 {
		t.Fatalf("entries = %d, want 4", len(es))
	}
	resume := BuildResume(es, 2, 4000, "")
	if !strings.Contains(resume, "второй") || !strings.Contains(resume, "третий") {
		t.Fatalf("resume missing tail content:\n%s", resume)
	}
	if strings.Contains(resume, "первый") {
		t.Fatalf("resume leaked too old content:\n%s", resume)
	}
}

func TestBuildResumeTruncation(t *testing.T) {
	es := []Entry{{Role: "user", Text: strings.Repeat("x", 100)}}
	out := BuildResume(es, 10, 50, "CTX: {{context}}")
	if len(out) > 60 {
		t.Fatalf("resume not truncated: %d", len(out))
	}
}
