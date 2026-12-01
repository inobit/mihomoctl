package configctl

import (
	"os"
	"path/filepath"
	"testing"
)

func setupTakeover(t *testing.T) (dir, target string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	target = filepath.Join(dir, "etc", "config.yaml")
	t.Setenv("MIHOMO_STARTUP_CONFIG", target)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(RuntimePath(), []byte("mixed-port: 7890\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, target
}

func TestPlanTakeoverMissing(t *testing.T) {
	_, target := setupTakeover(t)

	plan, err := PlanTakeover(target)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != TakeoverMissing || plan.NeedsConfirm() {
		t.Fatalf("不存在时无需确认: kind=%v", plan.Kind)
	}

	mode, err := plan.Execute("auto")
	if err != nil {
		t.Fatal(err)
	}
	if mode != "linked" {
		t.Fatalf("应优先建软链，实际: %s", mode)
	}
	if !samePath(target, RuntimePath()) {
		t.Fatal("软链未指向 runtime.yaml")
	}
}

// 首次接管普通文件：备份原文件后再建软链，原内容可从备份取回。
func TestPlanTakeoverFileBacksUp(t *testing.T) {
	_, target := setupTakeover(t)
	original := []byte("mixed-port: 1111\n")
	if err := os.WriteFile(target, original, 0o600); err != nil {
		t.Fatal(err)
	}

	plan, err := PlanTakeover(target)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != TakeoverFile || !plan.NeedsConfirm() {
		t.Fatalf("普通文件需要确认: kind=%v", plan.Kind)
	}
	if plan.Backup == "" {
		t.Fatal("应给出备份路径")
	}

	if _, err := plan.Execute("auto"); err != nil {
		t.Fatal(err)
	}
	backed, err := os.ReadFile(plan.Backup)
	if err != nil || string(backed) != string(original) {
		t.Fatalf("备份内容不正确: %q err=%v", backed, err)
	}
	if !samePath(target, RuntimePath()) {
		t.Fatal("软链未指向 runtime.yaml")
	}
}

func TestPlanTakeoverSymlinkElsewhere(t *testing.T) {
	dir, target := setupTakeover(t)
	other := filepath.Join(dir, "other.yaml")
	if err := os.WriteFile(other, []byte("mixed-port: 2222\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, target); err != nil {
		t.Skip("当前环境不支持软链")
	}

	plan, err := PlanTakeover(target)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != TakeoverSymlink || plan.OldTarget != other {
		t.Fatalf("应识别为指向其他文件的软链: kind=%v old=%q", plan.Kind, plan.OldTarget)
	}
	if _, err := plan.Execute("auto"); err != nil {
		t.Fatal(err)
	}
	if !samePath(target, RuntimePath()) {
		t.Fatal("软链未改指向 runtime.yaml")
	}
}

// Windows 上软链常因权限失败，copy 模式必须可用。
func TestTakeoverCopyFallback(t *testing.T) {
	_, target := setupTakeover(t)
	if err := os.WriteFile(target, []byte("mixed-port: 1111\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	plan, err := PlanTakeover(target)
	if err != nil {
		t.Fatal(err)
	}
	mode, err := plan.Execute("copy")
	if err != nil {
		t.Fatal(err)
	}
	if mode != "copy" {
		t.Fatalf("应使用复制模式，实际: %s", mode)
	}
	if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("copy 模式不应创建软链")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "mixed-port: 7890\n" {
		t.Fatalf("启动配置内容未同步: %q err=%v", data, err)
	}

	// 再次 apply（copy 模式）重新写入最新 runtime 内容。
	if err := writeFileAtomic(RuntimePath(), []byte("mixed-port: 7891\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteStartup(target); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(target)
	if string(data) != "mixed-port: 7891\n" {
		t.Fatalf("WriteStartup 未同步内容: %q", data)
	}
}

func TestPlanTakeoverAlreadyLinked(t *testing.T) {
	_, target := setupTakeover(t)
	if err := os.Symlink(RuntimePath(), target); err != nil {
		t.Skip("当前环境不支持软链")
	}

	plan, err := PlanTakeover(target)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != TakeoverAlready || plan.NeedsConfirm() {
		t.Fatalf("已接管时不应再询问: kind=%v", plan.Kind)
	}
	if !StartupSynced(target) {
		t.Fatal("已接管时应视为已同步")
	}
}

func TestPlanTakeoverNeedsRuntime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if _, err := PlanTakeover(filepath.Join(dir, "config.yaml")); err == nil {
		t.Fatal("runtime.yaml 不存在时应报错")
	}
}

// auto 模式不再自动降级：无权限时返回 LinkError，且不写目标文件。
func TestTakeoverSymlinkPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 下无法伪造权限失败")
	}
	dir, target := setupTakeover(t)
	roDir := filepath.Join(dir, "ro")
	if err := os.MkdirAll(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(roDir, 0o755) })
	roTarget := filepath.Join(roDir, "config.yaml")
	plan, err := PlanTakeover(roTarget)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Execute("auto"); err == nil {
		t.Fatal("无权限时应报错")
	} else if _, ok := err.(*LinkError); !ok {
		t.Fatalf("应返回 LinkError，实际: %T %v", err, err)
	}
	_ = target
}

// 复制模式：WriteStartup 把 runtime 内容写进启动配置（保持原文件名）。
func TestWriteStartupCopy(t *testing.T) {
	_, target := setupTakeover(t)
	if err := os.WriteFile(target, []byte("mixed-port: 1111\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(RuntimePath(), []byte("mixed-port: 7891\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteStartup(target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "mixed-port: 7891\n" {
		t.Fatalf("启动配置未写入: %q err=%v", data, err)
	}
	if !StartupSynced(target) {
		t.Fatal("写入后应视为已同步")
	}
}
