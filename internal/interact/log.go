package interact

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/inobit/mihomoctl/internal/client"
	"github.com/inobit/mihomoctl/internal/model"
)

const maxLogLines = 1000

type logEntry struct {
	Time    string
	Level   string
	Message string
}

// logMatches 按空格拆词做 AND 过滤，每个词可命中任意列。
func logMatches(e logEntry, query string) bool {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return true
	}
	hay := strings.ToLower(e.Time + " " + e.Level + " " + e.Message)
	for _, term := range terms {
		if !strings.Contains(hay, term) {
			return false
		}
	}
	return true
}

type logLineMsg struct{ entry logEntry }
type logStreamEndMsg struct{ err error }

type logModel struct {
	client *client.Client
	level  string
	ctx    context.Context
	cancel context.CancelFunc

	lines    []logEntry
	filtered []logEntry
	query    string
	editing  bool
	cursor   int
	follow   bool

	lineCh     chan logEntry
	doneCh     chan error
	streamDone bool

	err      error
	width    int
	height   int
	quitting bool
}

// LogViewer 启动日志 TUI：/ 进入搜索，空格分隔多个词，跨所有列过滤。
func LogViewer(c *client.Client, level string) error {
	ctx, cancel := context.WithCancel(context.Background())
	m := &logModel{
		client: c,
		level:  level,
		ctx:    ctx,
		cancel: cancel,
		follow: true,
		lineCh: make(chan logEntry, 128),
		doneCh: make(chan error, 1),
	}
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	cancel()
	return err
}

func (m *logModel) Init() tea.Cmd {
	go func() {
		err := m.client.StreamLogEntries(m.ctx, m.level, func(line model.LogLine) {
			e := logEntry{
				Time:    time.Now().Format("15:04:05"),
				Level:   strings.ToUpper(line.Type),
				Message: line.Payload,
			}
			select {
			case m.lineCh <- e:
			case <-m.ctx.Done():
			}
		})
		m.doneCh <- err
		close(m.lineCh)
	}()
	return m.waitLine()
}

func (m *logModel) waitLine() tea.Cmd {
	return func() tea.Msg {
		entry, ok := <-m.lineCh
		if !ok {
			return logStreamEndMsg{err: <-m.doneCh}
		}
		return logLineMsg{entry: entry}
	}
}

func (m *logModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case logLineMsg:
		m.lines = append(m.lines, msg.entry)
		if len(m.lines) > maxLogLines {
			m.lines = append([]logEntry(nil), m.lines[len(m.lines)-maxLogLines:]...)
		}
		m.rebuildFiltered()
		if !m.streamDone {
			return m, m.waitLine()
		}
		return m, nil

	case logStreamEndMsg:
		m.streamDone = true
		if msg.err != nil && m.ctx.Err() == nil {
			m.err = msg.err
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *logModel) rebuildFiltered() {
	if strings.TrimSpace(m.query) == "" {
		m.filtered = m.lines
	} else {
		m.filtered = nil
		for _, e := range m.lines {
			if logMatches(e, m.query) {
				m.filtered = append(m.filtered, e)
			}
		}
	}
	if m.follow || m.cursor >= len(m.filtered) {
		m.cursor = len(m.filtered) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *logModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.editing {
		switch msg.String() {
		case "esc":
			m.editing = false
			m.query = ""
			m.rebuildFiltered()
			return m, nil
		case "enter":
			m.editing = false
			return m, nil
		case "ctrl+u":
			m.query = ""
			m.rebuildFiltered()
			return m, nil
		case " ", "space":
			m.query += " "
			m.rebuildFiltered()
			return m, nil
		case "backspace", "delete":
			runes := []rune(m.query)
			if len(runes) > 0 {
				m.query = string(runes[:len(runes)-1])
				m.rebuildFiltered()
			}
			return m, nil
		default:
			if msg.Type == tea.KeyRunes {
				m.query += searchText(msg.Runes)
				m.rebuildFiltered()
			}
			return m, nil
		}
	}

	// 一次收到多个字符时（粘贴或快速输入），首个字符是 "/" 也要进入搜索。
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 0 && msg.Runes[0] == '/' {
		m.editing = true
		m.query += searchText(msg.Runes[1:])
		m.rebuildFiltered()
		return m, nil
	}

	switch msg.String() {
	case "q", "ctrl+c":
		m.quitting = true
		return m, tea.Quit

	case "esc", "ctrl+u":
		// 有搜索时先撤销过滤；无搜索时 Esc 退出日志页。
		if m.query != "" {
			m.query = ""
			m.rebuildFiltered()
			return m, nil
		}
		if msg.String() == "esc" {
			m.quitting = true
			return m, tea.Quit
		}
		return m, nil

	case "/":
		m.editing = true
		return m, nil

	case "up", "k":
		m.follow = false
		if len(m.filtered) > 0 {
			m.cursor--
			if m.cursor < 0 {
				m.cursor = len(m.filtered) - 1
			}
		}
		return m, nil

	case "down", "j":
		if len(m.filtered) > 0 {
			m.cursor++
			if m.cursor >= len(m.filtered) {
				m.cursor = len(m.filtered) - 1
				m.follow = true
			}
		}
		return m, nil

	case "G":
		m.follow = true
		m.cursor = len(m.filtered) - 1
		if m.cursor < 0 {
			m.cursor = 0
		}
		return m, nil
	}
	return m, nil
}

func (m *logModel) View() string {
	if m.quitting {
		return ""
	}
	width := m.width
	if width == 0 {
		width = 80
	}
	height := m.height
	if height == 0 {
		height = 24
	}

	var b strings.Builder
	level := m.level
	if level == "" {
		level = "all"
	}
	b.WriteString(fmt.Sprintf("日志 (级别: %s)   显示 %d/%d", level, len(m.filtered), len(m.lines)))
	b.WriteString("\n")
	b.WriteString(dividerStyle.Render(strings.Repeat("─", width)))
	b.WriteString("\n")

	msgW := width - 22
	if msgW < 10 {
		msgW = 10
	}
	b.WriteString(hintStyle.Render("  " + padDisplay("时间", 8) + "  " + padDisplay("级别", 8) + "  " + truncateDisplay("消息", msgW)))
	b.WriteString("\n")

	rows := make([]string, len(m.filtered))
	for i, e := range m.filtered {
		rows[i] = padDisplay(e.Time, 8) + "  " + padDisplay(e.Level, 8) + "  " +
			truncateDisplay(e.Message, msgW)
	}
	// 固定行：标题 + 分隔线 + 表头 + 搜索输入 + 提示
	renderPagedRows(&b, rows, m.cursor, height, 5)

	if m.err != nil {
		b.WriteString(errorStyle.Render(fmt.Sprintf("  日志流错误: %v", m.err)))
		b.WriteString("\n")
	}

	if m.editing {
		b.WriteString(activeStyle.Render("/ " + m.query + "▋"))
	} else if m.query != "" {
		b.WriteString(hintStyle.Render("/ " + m.query + "  (Esc 清除)"))
	} else {
		b.WriteString(hintStyle.Render("/ 搜索 (空格分隔多个词，匹配所有列)"))
	}
	b.WriteString("\n")
	b.WriteString(hintStyle.Render("↑↓/jk 浏览  •  G 跟随最新  •  / 搜索  •  Enter 保留  •  Esc 清除/退出  •  q 退出"))
	return b.String()
}
