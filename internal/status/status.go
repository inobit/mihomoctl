// Package status 采集并渲染 mihomo 运行状态面板（一次性与常驻模式共用）。
package status

import (
	"fmt"
	"strings"
	"sync"

	"github.com/inobit/mihomoctl/internal/client"
	"github.com/inobit/mihomoctl/internal/model"
	"github.com/mattn/go-runewidth"
)

// Snapshot 汇总一次状态采集的全部数据；nil 表示该项获取失败。
type Snapshot struct {
	Version     *model.VersionInfo
	Config      *model.ConfigInfo
	Traffic     *model.TrafficInfo
	Memory      *model.MemoryInfo
	Connections *model.ConnectionsResponse
	Groups      int
	Proxies     map[string]model.ProxyInfo
	ProxyProv   map[string]model.ProviderInfo
	RuleProv    map[string]model.ProviderInfo
	Rules       int
}

// collectStatus 并发拉取各端点；单项失败只让该项显示为 "-"。
func Collect(c *client.Client) *Snapshot {
	s := &Snapshot{}
	var wg sync.WaitGroup
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}

	run(func() {
		if v, err := c.GetVersion(); err == nil {
			s.Version = v
		}
	})
	run(func() {
		if v, err := c.GetConfig(); err == nil {
			s.Config = v
		}
	})
	run(func() {
		if v, err := c.GetTraffic(); err == nil {
			s.Traffic = v
		}
	})
	run(func() {
		if v, err := c.GetMemory(); err == nil {
			s.Memory = v
		}
	})
	run(func() {
		if v, err := c.GetConnections(); err == nil {
			s.Connections = v
		}
	})
	run(func() {
		if v, err := c.GetGroups(); err == nil {
			s.Groups = len(v)
		}
	})
	run(func() {
		if v, err := c.GetProxies(); err == nil {
			s.Proxies = v
		}
	})
	run(func() {
		if v, err := c.GetProxyProviders(); err == nil {
			s.ProxyProv = v
		}
	})
	run(func() {
		if v, err := c.GetRuleProviders(); err == nil {
			s.RuleProv = v
		}
	})
	run(func() {
		if v, err := c.GetRules(); err == nil {
			s.Rules = len(v)
		}
	})
	wg.Wait()
	return s
}

// ---- 渲染 ----

// 用原生 ANSI 而不是 lipgloss：lipgloss 会在首次渲染时查询终端背景色，
// 在 tmux/管道等不响应 OSC 11 的环境里会卡住。
const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiCyan  = "\x1b[36m"
	ansiGreen = "\x1b[32m"
	ansiGray  = "\x1b[90m"
)

var colorOn bool // 由 Render 的参数决定

func colorize(code, v string) string {
	if !colorOn {
		return v
	}
	return code + v + ansiReset
}

// 语义化快捷方式
func title(v string) string  { return colorize(ansiBold+ansiCyan, v) }
func good(v string) string   { return colorize(ansiGreen, v) }
func dim(v string) string    { return colorize(ansiGray, v) }
func border(v string) string { return colorize(ansiGray, v) }

func paint(on bool, onText, offText string) string {
	if on {
		return good(onText)
	}
	return dim(offText)
}

type card struct {
	title string
	rows  []string
}

// Render 以面板形式输出；color 为 false 时退化为纯文本行。
func Render(s *Snapshot, width int, color bool) string {
	prev := colorOn
	colorOn = color
	defer func() { colorOn = prev }()

	header := statusHeader(s)
	cards := statusCards(s)

	if !colorOn {
		var b strings.Builder
		b.WriteString(header + "\n")
		b.WriteString(strings.Repeat("-", 64) + "\n")
		for _, c := range cards {
			b.WriteString("[" + c.title + "]\n")
			for _, row := range c.rows {
				b.WriteString("  " + row + "\n")
			}
		}
		return b.String()
	}

	if width <= 0 {
		width = 96
	}
	return header + "\n" + renderPanels(cards, width)
}

// renderPanels 两列排布面板，宽度不够时单列。
func renderPanels(cards []card, termWidth int) string {
	const gap = 2
	cols := 2
	colWidth := (termWidth - gap) / cols
	if colWidth < 34 {
		cols = 1
		colWidth = termWidth - 2
	}

	var lines []string
	for i := 0; i < len(cards); i += cols {
		end := i + cols
		if end > len(cards) {
			end = len(cards)
		}
		var boxes []string
		maxLines := 0
		for _, c := range cards[i:end] {
			boxes = append(boxes, renderCard(c, colWidth))
			if n := len(c.rows) + 2; n > maxLines {
				maxLines = n
			}
		}
		// 补齐行数，保证同一行面板高度一致
		for j, box := range boxes {
			if n := strings.Count(box, "\n") + 1; n < maxLines {
				boxes[j] = padBox(box, maxLines, colWidth)
			}
		}
		lines = append(lines, joinBoxes(boxes))
	}
	return strings.Join(lines, "\n") + "\n"
}

// renderCard 画一个带标题的圆角面板。
func renderCard(c card, width int) string {
	inner := width - 4 // 左右边框 + 各一格内边距
	if inner < 10 {
		inner = 10
	}
	headerText := " " + c.title + " "
	// 顶边为 "╭─" + 标题 + 填充 + "╮"，比数据行多一个边框字符
	fill := inner + 1 - runewidth.StringWidth(headerText)
	if fill < 0 {
		headerText = truncateDisplay(c.title, inner)
		fill = 0
	}
	var b strings.Builder
	b.WriteString(border("╭─") + title(headerText) + border(strings.Repeat("─", fill)+"╮") + "\n")
	for _, row := range c.rows {
		b.WriteString(border("│") + " " + padDisplay(fitDisplay(row, inner), inner) + " " + border("│") + "\n")
	}
	b.WriteString(border("╰" + strings.Repeat("─", inner+2) + "╯"))
	return b.String()
}

// padBox 给面板底部补空行，使并排的两个面板等高。
func padBox(box string, targetLines, width int) string {
	have := strings.Count(box, "\n") + 1
	inner := width - 4
	if inner < 10 {
		inner = 10
	}
	parts := strings.Split(box, "\n")
	// 最后一行是底边框，空行要插在它之前
	bottom := parts[len(parts)-1]
	body := parts[:len(parts)-1]
	for have < targetLines {
		body = append(body, border("│")+" "+strings.Repeat(" ", inner)+" "+border("│"))
		have++
	}
	return strings.Join(append(body, bottom), "\n")
}

// statusHeader 标题行：版本 · 模式 · TUN · 策略组数
func statusHeader(s *Snapshot) string {
	parts := []string{"mihomo"}
	if s.Version != nil && s.Version.Version != "" {
		parts[0] = "mihomo " + s.Version.Version
	}
	if s.Config != nil {
		parts = append(parts, "模式 "+title(s.Config.Mode))
		parts = append(parts, "TUN "+tunText(s.Config.Tun))
		if s.Config.IPv6 {
			parts = append(parts, "ipv6 开")
		}
	}
	if s.Groups > 0 {
		parts = append(parts, fmt.Sprintf("策略组 %d", s.Groups))
	}
	return title(parts[0]) + "  " + strings.Join(parts[1:], "   ")
}

func tunText(t *model.TunConfig) string {
	switch {
	case t == nil:
		return dim("未知")
	case t.Enable:
		if t.Stack != "" {
			return good("开(" + t.Stack + ")")
		}
		return good("开")
	default:
		return dim("关")
	}
}

// statusCards 组织成 6 个面板。
func statusCards(s *Snapshot) []card {
	return []card{
		trafficCard(s),
		connCard(s),
		inboundCard(s),
		networkCard(s),
		scaleCard(s),
		ruleCard(s),
	}
}

func kv(label, value string) string {
	return dim(label) + "  " + value
}

func trafficCard(s *Snapshot) card {
	c := card{title: "流量"}
	if s.Traffic == nil {
		return card{title: c.title, rows: []string{dim("不可用")}}
	}
	c.rows = []string{
		kv("实时", good("上传 "+formatBytes(float64(s.Traffic.Up))+"/s")+"   "+
			good("下载 "+formatBytes(float64(s.Traffic.Down))+"/s")),
		kv("累计", "上传 "+formatBytes(float64(s.Traffic.UpTotal))+"   下载 "+formatBytes(float64(s.Traffic.DownTotal))),
	}
	return c
}

func connCard(s *Snapshot) card {
	c := card{title: "连接 / 内存"}
	active := "-"
	if s.Connections != nil {
		active = fmt.Sprintf("%d", len(s.Connections.Connections))
	}
	c.rows = append(c.rows, kv("活跃", title(active)))
	if s.Connections != nil {
		c.rows = append(c.rows, kv("本次", fmt.Sprintf("上传 %s   下载 %s",
			formatBytes(float64(s.Connections.UploadTotal)), formatBytes(float64(s.Connections.DownloadTotal)))))
	}
	mem := "-"
	if s.Memory != nil {
		mem = formatBytes(float64(s.Memory.Inuse))
		if s.Memory.Oslimit > 0 {
			mem += " / " + formatBytes(float64(s.Memory.Oslimit))
		}
	}
	c.rows = append(c.rows, kv("内存", mem))
	if s.Config != nil && s.Config.LogLevel != "" {
		c.rows = append(c.rows, kv("日志", s.Config.LogLevel))
	}
	return c
}

func inboundCard(s *Snapshot) card {
	c := card{title: "入口"}
	if s.Config == nil {
		return card{title: c.title, rows: []string{dim("不可用")}}
	}
	cfg := s.Config
	var ports []string
	for _, p := range []struct {
		label string
		port  int
	}{
		{"mixed", cfg.MixedPort}, {"http", cfg.Port}, {"socks", cfg.SocksPort},
		{"redir", cfg.RedirPort}, {"tproxy", cfg.TProxyPort},
	} {
		if p.port > 0 {
			ports = append(ports, fmt.Sprintf("%s %d", p.label, p.port))
		}
	}
	if len(ports) == 0 {
		ports = append(ports, dim("无监听端口"))
	}
	bind := cfg.BindAddress
	if bind == "" {
		bind = "*"
	}
	c.rows = []string{
		kv("端口", strings.Join(ports, "   ")),
		kv("LAN", paint(cfg.AllowLan, "allow-lan 开", "allow-lan 关")+"   bind "+bind),
	}
	if cfg.Tun != nil && cfg.Tun.Enable {
		var extras []string
		if cfg.Tun.Device != "" {
			extras = append(extras, "设备 "+cfg.Tun.Device)
		}
		if cfg.Tun.AutoRoute {
			extras = append(extras, "auto-route")
		}
		c.rows = append(c.rows, kv("TUN", strings.Join(extras, "   ")))
	}
	return c
}

func networkCard(s *Snapshot) card {
	c := card{title: "网络"}
	if s.Config == nil {
		return card{title: c.title, rows: []string{dim("不可用")}}
	}
	cfg := s.Config
	c.rows = []string{
		kv("开关", "嗅探 "+paint(cfg.Sniffing, "开", "关")+"   TCP 并发 "+paint(cfg.TCPConcurrent, "开", "关")),
	}
	var extra []string
	if cfg.FindProcess != "" {
		extra = append(extra, "进程匹配 "+cfg.FindProcess)
	}
	if cfg.InterfaceName != "" {
		extra = append(extra, "出口网卡 "+cfg.InterfaceName)
	}
	if len(extra) > 0 {
		c.rows = append(c.rows, kv("其它", strings.Join(extra, "   ")))
	}
	return c
}

func scaleCard(s *Snapshot) card {
	c := card{title: "节点"}
	nodes, groups := "-", "-"
	if s.Proxies != nil {
		groups = fmt.Sprintf("%d", s.Groups)
		n := len(s.Proxies) - s.Groups
		if n < 0 {
			n = 0
		}
		nodes = fmt.Sprintf("%d", n)
	}
	c.rows = append(c.rows, kv("节点", title(nodes)+" 个"))
	c.rows = append(c.rows, kv("策略组", groups+" 个"))
	if s.ProxyProv != nil {
		total := 0
		for _, p := range s.ProxyProv {
			total += len(p.Proxies)
		}
		c.rows = append(c.rows, kv("提供者", fmt.Sprintf("%d 个（节点 %d）", len(s.ProxyProv), total)))
	}
	return c
}

func ruleCard(s *Snapshot) card {
	c := card{title: "规则"}
	ruleLine := "-"
	if s.Rules > 0 {
		ruleLine = title(fmt.Sprintf("%d", s.Rules)) + " 条"
	}
	c.rows = append(c.rows, kv("规则", ruleLine))
	if s.RuleProv != nil {
		total := 0
		for _, p := range s.RuleProv {
			total += p.RuleCount
		}
		c.rows = append(c.rows, kv("规则集", fmt.Sprintf("%d 个（条目 %d）", len(s.RuleProv), total)))
	}
	if s.Config != nil {
		c.rows = append(c.rows, kv("控制器", controller))
	}
	return c
}

// formatBytes 人类可读的字节数。
func formatBytes(b float64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%.0f B", b)
	}
	div, exp := float64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", b/div, "KMGTPE"[exp])
}

// controller 显示用的 API 地址，由调用方注入（避免 status 包依赖 viper）。
var controller = "-"

// SetController 设置状态页展示的控制器地址。
func SetController(addr string) {
	if addr != "" {
		controller = addr
	}
}

// joinBoxes 把同一行的多个面板逐行横向拼接（按显示宽度对齐）。
func joinBoxes(boxes []string) string {
	if len(boxes) == 0 {
		return ""
	}
	parts := make([][]string, len(boxes))
	height := 0
	for i, b := range boxes {
		parts[i] = strings.Split(b, "\n")
		if len(parts[i]) > height {
			height = len(parts[i])
		}
	}
	widths := make([]int, len(boxes))
	for i, p := range parts {
		for _, l := range p {
			if w := runewidth.StringWidth(stripANSI(l)); w > widths[i] {
				widths[i] = w
			}
		}
	}
	var out []string
	for row := 0; row < height; row++ {
		var line strings.Builder
		for i := range boxes {
			if i > 0 {
				line.WriteString("  ")
			}
			content := ""
			if row < len(parts[i]) {
				content = parts[i][row]
			}
			line.WriteString(content)
			if pad := widths[i] - runewidth.StringWidth(stripANSI(content)); pad > 0 {
				line.WriteString(strings.Repeat(" ", pad))
			}
		}
		out = append(out, strings.TrimRight(line.String(), " "))
	}
	return strings.Join(out, "\n")
}

// fitDisplay 按显示宽度截断，ANSI 转义序列按零宽处理。
func fitDisplay(s string, w int) string {
	if runewidth.StringWidth(stripANSI(s)) <= w {
		return s
	}
	var b strings.Builder
	cur := 0
	inEsc := false
	for _, r := range s {
		if r == 0x1b {
			inEsc = true
			b.WriteRune(r)
			continue
		}
		if inEsc {
			b.WriteRune(r)
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		rw := runewidth.RuneWidth(r)
		if cur+rw > w-1 {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	b.WriteString("…")
	if colorOn {
		b.WriteString(ansiReset)
	}
	return b.String()
}

// stripANSI 去掉 ANSI 转义，用于计算显示宽度。
func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for _, r := range s {
		switch {
		case r == 0x1b:
			inEsc = true
		case inEsc:
			if r == 'm' {
				inEsc = false
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- 文本宽度辅助（CJK 按 2 列） ----

func padDisplay(s string, w int) string {
	d := runewidth.StringWidth(stripANSI(s))
	if d >= w {
		return s
	}
	return s + strings.Repeat(" ", w-d)
}

func truncateDisplay(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if runewidth.StringWidth(stripANSI(s)) <= w {
		return s
	}
	if w == 1 {
		return "…"
	}
	target := w - 1
	cur := 0
	var b strings.Builder
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if cur+rw > target {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	return b.String() + "…"
}
