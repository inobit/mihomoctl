package interact

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestLogMatches(t *testing.T) {
	e := logEntry{Time: "12:00:01", Level: "ERROR", Message: "proxy group timeout"}

	cases := []struct {
		query string
		want  bool
	}{
		{"", true},
		{"   ", true},
		{"error", true},
		{"ERROR proxy", true},
		{"12:00 timeout", true},
		{"timeout proxy group", true},
		{"error missing", false},
		{"12:00 info", false},
	}
	for _, tc := range cases {
		if got := logMatches(e, tc.query); got != tc.want {
			t.Errorf("logMatches(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestLogMatchesAcrossColumnsWithSpaces(t *testing.T) {
	e := logEntry{Time: "09:30:00", Level: "WARNING", Message: "dns 解析失败 example.com"}
	if !logMatches(e, "warning dns 失败") {
		t.Fatal("分词 AND 过滤应命中不同列")
	}
	if logMatches(e, "warning dns 成功") {
		t.Fatal("任一词未命中应被过滤")
	}
}

func TestSearchCommitAndClear(t *testing.T) {
	m := &logModel{
		lines:  []logEntry{{Time: "12:00:00", Level: "ERROR", Message: "proxy timeout"}},
		follow: true,
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	if !m.editing {
		t.Fatal("/ 应进入输入态")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("error")})
	if m.query != "error" || len(m.filtered) != 1 {
		t.Fatalf("实时过滤失败: query=%q filtered=%d", m.query, len(m.filtered))
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.editing || m.query != "error" {
		t.Fatal("Enter 应退出输入但保留搜索")
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "" || len(m.filtered) != len(m.lines) {
		t.Fatalf("Esc 应撤销搜索: query=%q filtered=%d", m.query, len(m.filtered))
	}
	if m.quitting {
		t.Fatal("有搜索时 Esc 不应退出页面")
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.quitting {
		t.Fatal("无搜索时 Esc 应退出页面")
	}
}
