package configctl

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/inobit/mihomoctl/internal/client"
)

const (
	maxRemoteBytes  = 10 << 20
	validateTimeout = 60 * time.Second
	fetchTimeout    = 30 * time.Second
	keepBackups     = 5
)

// ApplyOptions 允许用 flag/环境变量临时覆盖配置来源和 API 连接信息。
type ApplyOptions struct {
	Force        bool          // 同时重建全部入站监听（PUT /configs?force=true）
	Refresh      bool          // 强制重新下载 remote、重兤装 runtime（忽略时间窗）
	MaxAge       time.Duration // 时间窗内直接复用已有 runtime；<=0 表示禁用复用
	Remote       string
	Server       string
	Secret       string
	SkipTakeover bool                     // 只对当前进程生效，不改动 mihomo 启动配置
	LinkMode     string                   // auto（默认，仅软链）/ symlink / copy
	Confirm      func(*TakeoverPlan) bool // 首次接管时的交互确认；nil 表示不自动接管
	Overrides    Overrides                // 命令行对 bin/home/config 的临时覆盖
}

// ApplyResult 描述本次装配结果，Warnings 需由调用方展示。
type ApplyResult struct {
	Source       string // local+remote / local / remote
	Runtime      string
	Target       *Target // 本次使用的启动方式（bin/home/config）
	Backup       string
	Takeover     string // linked / copy / ""（未接管）
	TakeoverPath string // 被接管的启动配置路径
	NextStep     string // 需要用户手动做的下一步
	Warnings     []string
}

// Apply 装配 runtime 配置、校验、落盘并通过 API 生效。
// 校验失败时只返回错误，不写文件也不 reload；生效失败时尝试回滚上一版。
func Apply(opts ApplyOptions) (*ApplyResult, error) {
	res := &ApplyResult{Runtime: RuntimePath()}
	if opts.LinkMode == "" {
		opts.LinkMode = "auto"
	}

	// pre-check：先确定 bin/home/config，探测失败时什么都不做。
	target, err := ResolveTarget(opts.Overrides)
	if err != nil {
		return nil, err
	}
	res.Target = target
	res.Warnings = append(res.Warnings, target.Warnings...)

	l, err := LoadLocal()
	if err != nil {
		return nil, err
	}
	if l == nil || !l.Exists {
		res.Warnings = append(res.Warnings, "未找到 local.yaml，跳过本地配置（不会自动 init）")
	}

	var localBytes []byte
	if l != nil && l.Exists {
		localBytes, err = os.ReadFile(LocalPath())
		if err != nil {
			return nil, err
		}
	}

	remoteURL := opts.Remote
	if remoteURL == "" && l != nil {
		remoteURL = l.Remote()
	}
	if remoteURL == "" {
		remoteURL = os.Getenv("MIHOMO_REMOTE")
	}

	var remoteBytes []byte
	var merged []byte
	var cached bool
	if !opts.Refresh {
		if meta, ok := reusableRuntime(localBytes, remoteURL, opts.MaxAge); ok {
			merged, err = os.ReadFile(RuntimePath())
			if err != nil {
				return nil, err
			}
			res.Source = meta.Source
			cached = true
		}
	}

	if !cached {
		if remoteURL != "" {
			remoteBytes, err = fetchRemote(remoteURL)
			if err != nil {
				return nil, err
			}
		}

		switch {
		case len(localBytes) > 0 && len(remoteBytes) > 0:
			res.Source = "local+remote"
		case len(localBytes) > 0:
			res.Source = "local"
		case len(remoteBytes) > 0:
			res.Source = "remote"
		default:
			return nil, fmt.Errorf("既没有 local.yaml 也没有 remote 配置，无法生成 runtime")
		}

		merged, err = BuildRuntime(localBytes, remoteBytes)
		if err != nil {
			return nil, err
		}
	}

	if cached {
		res.Warnings = append(res.Warnings, fmt.Sprintf("复用 %s 内生成的 runtime（加 -f 强制重新拉取）", opts.MaxAge))
	}

	server, secret, err := APIFromYAML(merged)
	if err != nil {
		return nil, err
	}
	if server == "" {
		return nil, fmt.Errorf("runtime 缺少 external-controller，无法连接 mihomo API")
	}
	if secret == "" {
		res.Warnings = append(res.Warnings, "runtime 未配置 secret，API 将无鉴权暴露")
	}

	// 校验守门：失败时磁盘与运行中的配置都保持原样。
	if err := Validate(merged, target); err != nil {
		return nil, err
	}

	prev, backupPath, err := backupRuntime()
	if err != nil {
		return nil, err
	}
	res.Backup = backupPath

	if err := writeFileAtomic(RuntimePath(), merged, 0600); err != nil {
		return nil, err
	}
	if !cached {
		saveBuildMeta(buildMeta{
			BuiltAt:   time.Now(),
			Source:    res.Source,
			Remote:    remoteURL,
			LocalHash: localFingerprint(localBytes),
		})
	}

	c := newAPIClient(merged, opts)
	if err := c.ReloadWithPayload(string(merged), opts.Force); err != nil {
		if rerr := restore(prev, opts, c); rerr != nil {
			return nil, fmt.Errorf("应用失败: %v；回滚也失败: %w", err, rerr)
		}
		return nil, fmt.Errorf("应用失败，已回滚上一版配置: %w", err)
	}
	if _, err := c.GetConfig(); err != nil {
		if rerr := restore(prev, opts, c); rerr != nil {
			return nil, fmt.Errorf("应用后健康检查失败: %v；回滚也失败: %w", err, rerr)
		}
		return nil, fmt.Errorf("应用后健康检查失败，已回滚上一版配置: %w", err)
	}

	// 配置已生效后再接管启动配置：接管失败不影响当前进程，但会带着错误返回，
	// 让用户决定提权重试或改用复制方式。
	if err := takeover(res, opts, target.Config); err != nil {
		return res, err
	}
	return res, nil
}

// takeover 让 mihomo 的启动配置与 runtime.yaml 同步。
// 已在同步状态时不询问；首次接管且会覆盖现有配置时才请求确认。
func takeover(res *ApplyResult, opts ApplyOptions, configPath string) error {
	if opts.SkipTakeover {
		if !StartupSynced(configPath) {
			w := fmt.Sprintf("%s 与 runtime.yaml 未同步", configPath)
			res.Warnings = append(res.Warnings, w+"（--payload-only：本次仅影响当前进程）")
			res.NextStep = "runtime.yaml 已生成并对当前进程生效；想让重启也生效请执行 mihomoctl config apply（不带 --payload-only）"
		}
		return nil
	}

	plan, err := PlanTakeover(configPath)
	if err != nil {
		res.Warnings = append(res.Warnings, err.Error())
		return nil
	}
	if plan.Kind == TakeoverAlready {
		return nil // 已在同步状态，不重复汇报
	}
	// --link-mode copy 是用户显式选择：直接覆盖启动配置，不再询问。
	if !plan.NeedsConfirm() || opts.LinkMode == "copy" {
		return execTakeover(res, plan, opts.LinkMode)
	}

	if opts.Confirm == nil || !opts.Confirm(plan) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s 未接管（已拒绝），本次只对当前进程生效，重启后会失效", plan.Target))
		res.NextStep = "确认接管后可再次执行 mihomoctl config apply，或运行 mihomoctl config adopt"
		return nil
	}

	return execTakeover(res, plan, opts.LinkMode)
}

// execTakeover 执行接管；失败（典型是权限不足）时返回 LinkError，
// 由命令层提示“提权重试”或“改用复制模式”，不静默降级。
func execTakeover(res *ApplyResult, plan *TakeoverPlan, mode string) error {
	used, err := plan.Execute(mode)
	if err != nil {
		return err
	}
	recordTakeover(res, plan, used)
	return nil
}

func recordTakeover(res *ApplyResult, plan *TakeoverPlan, mode string) {
	if mode == "linked" {
		res.Takeover = "linked"
	} else {
		res.Takeover = "copy"
	}
	res.TakeoverPath = plan.Target
}

// Rollback 恢复指定备份（缺省为最新一份）并立即生效。
func Rollback(file string, opts ApplyOptions) error {
	if file == "" {
		var err error
		file, err = latestBackup()
		if err != nil {
			return err
		}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("读取备份 %s 失败: %w", file, err)
	}
	target, err := ResolveTarget(opts.Overrides)
	if err != nil {
		return err
	}
	if err := Validate(data, target); err != nil {
		return err
	}
	if err := writeFileAtomic(RuntimePath(), data, 0600); err != nil {
		return err
	}
	// 默认只回滚 runtime.yaml（软链会自动跟随）；显式 --link-mode copy 才改写启动配置。
	if opts.LinkMode == "copy" {
		if err := WriteStartup(target.Config); err != nil {
			return fmt.Errorf("runtime.yaml 已回滚，但启动配置写入失败: %w", err)
		}
	}
	if err := newAPIClient(data, opts).ReloadWithPayload(string(data), opts.Force); err != nil {
		return fmt.Errorf("回滚配置已写入 %s，但 API 生效失败: %w", RuntimePath(), err)
	}
	return nil
}

func fetchRemote(rawURL string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("远程配置地址无效: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载远程配置失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载远程配置失败: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRemoteBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取远程配置失败: %w", err)
	}
	if len(data) > maxRemoteBytes {
		return nil, fmt.Errorf("远程配置超过 %d 字节上限", maxRemoteBytes)
	}
	return data, nil
}

// Validate 用 mihomo 自身的 -t 模式校验配置；不启动监听，失败时不产生任何副作用。
func Validate(data []byte, target *Target) error {
	if target == nil {
		return fmt.Errorf("缺少 mihomo 启动方式（bin/home），无法校验")
	}
	ctx, cancel := context.WithTimeout(context.Background(), validateTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, target.Bin, "-t", "-d", target.Home, "-f", "-")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("mihomo 配置校验超时（%s）", validateTimeout)
	}
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("mihomo 配置校验失败: %s", msg)
	}
	return nil
}

func backupRuntime() (prev []byte, path string, err error) {
	data, err := os.ReadFile(RuntimePath())
	if os.IsNotExist(err) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("读取当前 runtime 失败: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, "", nil
	}
	if err := os.MkdirAll(BackupDir(), 0700); err != nil {
		return nil, "", err
	}
	path = filepath.Join(BackupDir(), time.Now().Format("20060102-150405")+".yaml")
	if err := writeFileAtomic(path, data, 0600); err != nil {
		return nil, "", err
	}
	pruneBackups()
	return data, path, nil
}

func pruneBackups() {
	entries, err := os.ReadDir(BackupDir())
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for i := 0; i < len(names)-keepBackups; i++ {
		os.Remove(filepath.Join(BackupDir(), names[i]))
	}
}

func latestBackup() (string, error) {
	entries, err := os.ReadDir(BackupDir())
	if err != nil || len(entries) == 0 {
		return "", fmt.Errorf("没有可回滚的备份，请指定备份文件路径")
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return "", fmt.Errorf("没有可回滚的备份，请指定备份文件路径")
	}
	sort.Strings(names)
	return filepath.Join(BackupDir(), names[len(names)-1]), nil
}

func targetOf(opts ApplyOptions) *Target {
	t, err := ResolveTarget(opts.Overrides)
	if err != nil {
		return nil
	}
	return t
}

func configOf(opts ApplyOptions) string {
	if t := targetOf(opts); t != nil {
		return t.Config
	}
	return ""
}

func restore(prev []byte, opts ApplyOptions, c *client.Client) error {
	if len(prev) == 0 {
		return fmt.Errorf("没有上一版 runtime 可回滚（首次装配），请手动恢复 %s", RuntimePath())
	}
	if err := Validate(prev, targetOf(opts)); err != nil {
		return fmt.Errorf("上一版配置校验失败，无法自动回滚: %w", err)
	}
	if err := writeFileAtomic(RuntimePath(), prev, 0600); err != nil {
		return err
	}
	if opts.LinkMode == "copy" {
		if err := WriteStartup(configOf(opts)); err != nil {
			return fmt.Errorf("runtime.yaml 已恢复，但启动配置写入失败: %w", err)
		}
	}
	if err := c.ReloadWithPayload(string(prev), opts.Force); err != nil {
		return err
	}
	_, err := c.GetConfig()
	return err
}

func newAPIClient(configBytes []byte, opts ApplyOptions) *client.Client {
	server, secret, err := APIFromYAML(configBytes)
	if err != nil {
		server, secret = "", ""
	}
	if opts.Server != "" {
		server = opts.Server
	}
	if opts.Secret != "" {
		secret = opts.Secret
	}
	if v := os.Getenv("MIHOMO_SERVER"); v != "" {
		server = v
	}
	if v := os.Getenv("MIHOMO_SECRET"); v != "" {
		secret = v
	}
	if server != "" && !strings.HasPrefix(server, "http") {
		server = "http://" + server
	}
	return client.New(server, secret)
}
