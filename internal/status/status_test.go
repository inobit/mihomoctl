package status

import (
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

// 面板每行的显示宽度必须一致，否则边框会错位。
func TestRenderCardAligned(t *testing.T) {
	colorOn = true
	defer func() { colorOn = false }()

	c := card{title: "流量", rows: []string{
		dim("实时") + "  " + good("上传 1.2 MB/s") + "   " + good("下载 8.4 MB/s"),
		dim("累计") + "  上传 12.3 GB   下载 210.9 GB",
	}}
	box := renderCard(c, 48)
	lines := strings.Split(box, "\n")
	want := runewidth.StringWidth(stripANSI(lines[0]))
	for i, l := range lines {
		if got := runewidth.StringWidth(stripANSI(l)); got != want {
			t.Fatalf("第 %d 行宽度 %d，期望 %d：%q", i, got, want, l)
		}
	}
}

func TestFitDisplay(t *testing.T) {
	colorOn = false
	long := "端口  mixed 7890 http 7891 socks 7892"
	got := fitDisplay(long, 20)
	if w := runewidth.StringWidth(got); w > 20 {
		t.Fatalf("截断后宽度 %d 超过 20: %q", w, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("超长内容应带省略号: %q", got)
	}
	if fitDisplay("短", 20) != "短" {
		t.Fatal("未超长不应改动")
	}
}

func TestStripANSIAndPad(t *testing.T) {
	s := "\x1b[36mabc\x1b[0m"
	if stripANSI(s) != "abc" {
		t.Fatalf("stripANSI 失败: %q", stripANSI(s))
	}
	if got := padDisplay(s, 5); runewidth.StringWidth(stripANSI(got)) != 5 {
		t.Fatalf("padDisplay 宽度不对: %q", got)
	}
}
