package interact

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/inobit/mihomoctl/internal/client"
	"github.com/inobit/mihomoctl/internal/status"
)

// Dashboard 常驻状态面板：类似 top，定时刷新，q 退出、p 暂停、r 立即刷新。
func Dashboard(c *client.Client, interval time.Duration) error {
	m := &dashboardModel{
		client:   c,
		interval: interval,
		lastAt:   time.Now(),
	}
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

type dashboardModel struct {
	client   *client.Client
	interval time.Duration

	snap *status.Snapshot
	err  error

	width    int
	height   int
	paused   bool
	lastAt   time.Time
	quitting bool
}

type dashTickMsg struct{}
type dashDataMsg struct {
	snap *status.Snapshot
	err  error
}

func (m *dashboardModel) Init() tea.Cmd {
	return tea.Batch(m.fetch(), m.tick())
}

func (m *dashboardModel) tick() tea.Cmd {
	return tea.Tick(m.interval, func(time.Time) tea.Msg { return dashTickMsg{} })
}

func (m *dashboardModel) fetch() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		snap := status.Collect(c)
		if snap.Config == nil {
			return dashDataMsg{err: fmt.Errorf("无法从 mihomo 读取配置")}
		}
		return dashDataMsg{snap: snap}
	}
}

func (m *dashboardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case dashDataMsg:
		m.lastAt = time.Now()
		if msg.snap != nil {
			m.snap = msg.snap
			m.err = nil
		} else {
			m.err = msg.err
		}
		return m, nil

	case dashTickMsg:
		if m.paused {
			return m, m.tick()
		}
		return m, tea.Batch(m.fetch(), m.tick())

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			m.quitting = true
			return m, tea.Quit
		case "p", " ":
			m.paused = !m.paused
			return m, nil
		case "r":
			return m, m.fetch()
		}
	}
	return m, nil
}

func (m *dashboardModel) View() string {
	if m.quitting {
		return ""
	}
	if m.snap == nil {
		if m.err != nil {
			return errorStyle.Render("状态获取失败: "+m.err.Error()) + "\n\n" + hintStyle.Render("q 退出 · r 重试")
		}
		return loadingStyle.Render("加载中...")
	}

	width := m.width
	if width == 0 {
		width = 96
	}
	body := status.Render(m.snap, width, true)

	state := fmt.Sprintf("更新于 %s · 每 %s 刷新", m.lastAt.Format("15:04:05"), m.interval)
	if m.paused {
		state += " · 已暂停"
	}
	footer := hintStyle.Render(state + "   q 退出 · p 暂停 · r 刷新")
	if m.err != nil {
		footer = errorStyle.Render("刷新失败: "+m.err.Error()) + "\n" + footer
	}

	// 高度不够时截断，避免 alt screen 抖动
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if m.height > 3 && len(lines) > m.height-2 {
		lines = lines[:m.height-2]
	}
	return strings.Join(lines, "\n") + "\n" + footer
}
