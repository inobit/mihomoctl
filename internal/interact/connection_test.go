package interact

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/inobit/mihomoctl/internal/model"
)

func sampleConn() model.ConnectionItem {
	return model.ConnectionItem{
		ID: "abcdef123456",
		Metadata: model.ConnectionMeta{
			SourceIP: "192.168.1.9", SourcePort: "50000",
			DestinationIP: "1.2.3.4", DestinationPort: "443", Host: "example.com",
		},
		Chains: []string{"自动选择", "日本节点"},
	}
}

// 搜索按展示的所有列匹配：ID / 来源 / 目标 / 链路。
func TestConnMatchesAllColumns(t *testing.T) {
	c := sampleConn()
	for _, q := range []string{"abcdef", "192.168", "example.com", "443", "日本", "runtime"} {
		if q == "runtime" {
			if connMatches(c, q) {
				t.Errorf("不应匹配 %q", q)
			}
			continue
		}
		if !connMatches(c, q) {
			t.Errorf("应匹配 %q", q)
		}
	}
	if !connMatches(c, "日本 example.com") {
		t.Error("空格分词应同时命中不同列")
	}
	if connMatches(c, "日本 不存在的词") {
		t.Error("任一词未命中应被过滤")
	}
}

// 日志页同样的键位语义：Enter 保留、Esc 清空、再 Esc 退出。
func TestConnectionSearchKeys(t *testing.T) {
	m := &connectionModel{
		conns:   []model.ConnectionItem{sampleConn()},
		groups:  map[string]model.GroupInfo{},
		loading: false,
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	if !m.editing {
		t.Fatal("/ 应进入搜索输入")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("example")})
	if len(m.visibleConns()) != 1 {
		t.Fatalf("应匹配 1 条，实际 %d", len(m.visibleConns()))
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("zzz")})
	if len(m.visibleConns()) != 0 {
		t.Fatal("不匹配时应过滤掉")
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.editing || m.query != "examplezzz" {
		t.Fatalf("Enter 应保留搜索: editing=%v query=%q", m.editing, m.query)
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.query != "" {
		t.Fatalf("Esc 应清空搜索: %q", m.query)
	}
	if m.quitting {
		t.Fatal("有搜索时 Esc 不应退出界面")
	}

	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.quitting {
		t.Fatal("无搜索时 Esc 应退出")
	}
}

// 策略聚合视图按类型/名称/连接数/链路过滤。
func TestPolicyMatches(t *testing.T) {
	st := policyStat{Name: "日本节点", IsGroup: false, Count: 3, Sample: []string{"自动选择", "日本节点"}}
	for _, q := range []string{"日本", "节点", "3", "自动选择"} {
		if !policyMatches(st, q) {
			t.Errorf("应匹配 %q", q)
		}
	}
	if policyMatches(st, "美国") {
		t.Error("不存在的词不应匹配")
	}
	if !policyMatches(st, "节点 3") {
		t.Error("多词应同时命中不同列")
	}
}

// 搜索范围是全部连接，而不是当前可见的一页。
func TestConnectionSearchCoversAllPages(t *testing.T) {
	m := &connectionModel{width: 80, height: 12, groups: map[string]model.GroupInfo{}}
	for i := 0; i < 60; i++ {
		host := "host-" + itoa(i) + ".example.com"
		m.conns = append(m.conns, model.ConnectionItem{
			ID:       "id" + itoa(i),
			Metadata: model.ConnectionMeta{SourceIP: "10.0.0.1", SourcePort: "1000", Host: host},
			Chains:   []string{"DIRECT"},
		})
	}
	// 只在最后一页里出现的目标
	m.conns[57].Metadata.Host = "needle.example.com"

	m.query = "needle"
	vis := m.visibleConns()
	if len(vis) != 1 || vis[0].Metadata.Host != "needle.example.com" {
		t.Fatalf("搜索应覆盖所有页，实际命中 %d 条", len(vis))
	}

	view := m.View()
	if !strings.Contains(view, "needle.example.com") {
		t.Fatalf("匹配项应出现在视图中:\n%s", view)
	}
	if strings.Contains(view, "上面还有") || strings.Contains(view, "下面还有") {
		t.Fatalf("过滤后只有一条，不应再有分页提示:\n%s", view)
	}

	// 清空搜索后恢复全部分页
	m.query = ""
	if got := len(m.visibleConns()); got != 60 {
		t.Fatalf("清空搜索应恢复 60 条，实际 %d", got)
	}
	if !strings.Contains(m.View(), "还有") {
		t.Fatal("未过滤且超出屏幕时应显示分页提示")
	}
}

// Alt+Tab 切窗口时 Windows 会把 Alt 的 NUL 字符按 KeyRunes 送进来，
// 不能把 "alt+…" 写进搜索框；AltGr 产生的可打印字符仍应写入。
func TestSearchIgnoresAltCtrlKeys(t *testing.T) {
	altTab := []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune{0}, Alt: true},
		{Type: tea.KeyTab, Alt: true},
	}

	m := &connectionModel{groups: map[string]model.GroupInfo{}, conns: []model.ConnectionItem{sampleConn()}}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, k := range altTab {
		m.handleKey(k)
	}
	if !m.editing || m.query != "" {
		t.Fatalf("Alt 组合键不应写入搜索: editing=%v query=%q", m.editing, m.query)
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'@'}, Alt: true})
	if m.query != "@" {
		t.Fatalf("AltGr 字符应写入搜索: %q", m.query)
	}

	lm := &logModel{follow: true}
	lm.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	for _, k := range altTab {
		lm.handleKey(k)
	}
	if !lm.editing || lm.query != "" {
		t.Fatalf("日志页 Alt 组合键不应写入搜索: editing=%v query=%q", lm.editing, lm.query)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}
