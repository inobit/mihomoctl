package cmd

import (
	"strings"
	"testing"

	"github.com/inobit/mihomoctl/internal/configctl"
)

// 只有“用 PATH 里的 mihomo 校验”才提示；local / 进程探测不打扰。
func TestValidatorLine(t *testing.T) {
	withSource := func(src string) *configctl.ApplyResult {
		return &configctl.ApplyResult{Target: &configctl.Target{
			Bin:     `D:\apps\Scoop\shims\mihomo.exe`,
			Version: "v1.19.29",
			Sources: map[string]string{"bin": src},
		}}
	}

	got := validatorLine(withSource("path"))
	for _, want := range []string{`D:\apps\Scoop\shims\mihomo.exe`, "PATH", "v1.19.29"} {
		if !strings.Contains(got, want) {
			t.Fatalf("PATH 来源应提示校验器，缺少 %q: %q", want, got)
		}
	}

	for _, src := range []string{"local", "flag", "env", "process", "none", ""} {
		if got := validatorLine(withSource(src)); got != "" {
			t.Fatalf("来源 %q 不应提示: %q", src, got)
		}
	}
	if validatorLine(&configctl.ApplyResult{}) != "" {
		t.Fatal("没有 target 时不应输出")
	}
}
