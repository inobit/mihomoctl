package configctl

import (
	"bytes"
	"context"
	"errors"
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
	SkipTakeover bool                                          // 只让运行中的 mihomo 生效，不改动启动配置
	LinkMode     string                                        // auto（默认，仅软链）/ symlink / copy
	Confirm      func(*TakeoverPlan) bool                      // 首次接管时的交互确认；nil 表示不自动接管
	Overrides    Overrides                                     // 命令行对 bin/home/config 的临时覆盖
	Timeout      time.Duration                                 // reload 超时（默认 60s，配置大/规则多时需要更久）
	OnPhase      func(name string)                             // 阶段开始回调，用于实时进度输出
	OnPhaseDone  func(name string, d time.Duration, err error) // 阶段结束回调
}

// PhaseTiming 记录单个阶段的耗时，供命令层汇总输出。
type PhaseTiming struct {
	Name    string
	Elapsed time.Duration
	Err     error
}

// ApplyResult 描述本次装配结果，Warnings 需由调用方展示。
type ApplyResult struct {
	Source       string // local+remote / local / remote
	Runtime      string
	Target       *Target // 本次使用的启动方式（bin/home/config）
	Backup       string
	Takeover     string // linked / copy / ""（未接管）
	TakeoverPath string // 被接管的启动配置路径
	SkipTakeover bool   // 本次是否跳过接管（--payload-only）
	Applied      bool   // runtime 是否已 reload 生效（接管失败时为 true）
	NextStep     string // 需要用户手动做的下一步
	Phases       []PhaseTiming
	Warnings     []string
}

// phaseTracker 统一记录每个阶段的耗时并回调进度。
type phaseTracker struct {
	opts   ApplyOptions
	phases []PhaseTiming
}

// skip 记录一个被跳过的阶段（仍走进度回调，便于界面显示）。
func (p *phaseTracker) skip(name string) {
	if p.opts.OnPhase != nil {
		p.opts.OnPhase(name)
	}
	p.phases = append(p.phases, PhaseTiming{Name: name})
	if p.opts.OnPhaseDone != nil {
		p.opts.OnPhaseDone(name, 0, nil)
	}
}

func (p *phaseTracker) run(name string, fn func() error) error {
	if p.opts.OnPhase != nil {
		p.opts.OnPhase(name)
	}
	start := time.Now()
	err := fn()
	d := time.Since(start)
	p.phases = append(p.phases, PhaseTiming{Name: name, Elapsed: d, Err: err})
	if p.opts.OnPhaseDone != nil {
		p.opts.OnPhaseDone(name, d, err)
	}
	return err
}

// Apply 装配 runtime 配置、校验、落盘并通过 API 生效。
// 校验失败时只返回错误，不写文件也不 reload；生效失败时尝试回滚上一版。
func Apply(opts ApplyOptions) (*ApplyResult, error) {
	res := &ApplyResult{Runtime: RuntimePath()}
	if opts.LinkMode == "" {
		opts.LinkMode = "auto"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultReloadTimeout
	}
	track := &phaseTracker{opts: opts}
	res.SkipTakeover = opts.SkipTakeover
	// 接管阶段的耗时扣除用户确认时间，否则会算成 7s。
	var promptElapsed time.Duration
	if opts.Confirm != nil {
		orig := opts.Confirm
		opts.Confirm = func(p *TakeoverPlan) bool {
			start := time.Now()
			ok := orig(p)
			promptElapsed += time.Since(start)
			return ok
		}
	}
	finish := func() {
		res.Phases = track.phases
		if promptElapsed > 0 {
			for i := range res.Phases {
				if res.Phases[i].Name == "接管启动配置" && res.Phases[i].Elapsed > promptElapsed {
					res.Phases[i].Elapsed -= promptElapsed
				}
			}
		}
	}

	// pre-check：先确定 bin/home/config，探测失败时什么都不做。
	var target *Target
	if err := track.run("解析启动方式", func() error {
		t, err := ResolveTarget(opts.Overrides)
		target = t
		return err
	}); err != nil {
		finish()
		return res, err
	}
	res.Target = target
	res.Warnings = append(res.Warnings, target.Warnings...)

	l, err := LoadLocal()
	if err != nil {
		return res, err
	}
	if l == nil || !l.Exists {
		res.Warnings = append(res.Warnings, "未找到 local.yaml，跳过本地配置（不会自动 init）")
	}

	var localBytes []byte
	if l != nil && l.Exists {
		localBytes, err = os.ReadFile(LocalPath())
		if err != nil {
			return res, err
		}
	}

	remoteURL := opts.Remote
	if remoteURL == "" && l != nil {
		remoteURL = l.Remote()
	}
	if remoteURL == "" {
		remoteURL = os.Getenv("MIHOMO_REMOTE")
	}

	var merged []byte
	var cached bool
	if !opts.Refresh {
		if meta, ok := reusableRuntime(localBytes, remoteURL, opts.MaxAge); ok {
			merged, err = os.ReadFile(RuntimePath())
			if err != nil {
				return res, err
			}
			res.Source = meta.Source
			cached = true
		}
	}

	if !cached {
		var remoteBytes []byte
		if remoteURL != "" {
			if err := track.run("下载订阅", func() error {
				var e error
				remoteBytes, e = fetchRemote(remoteURL)
				return e
			}); err != nil {
				finish()
				return res, err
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
			return res, fmt.Errorf("既没有 local.yaml 也没有 remote 配置，无法生成 runtime")
		}

		if err := track.run("合并配置", func() error {
			var e error
			merged, e = BuildRuntime(localBytes, remoteBytes)
			return e
		}); err != nil {
			finish()
			return res, err
		}
	}

	if cached {
		res.Warnings = append(res.Warnings, fmt.Sprintf("复用 %s 内生成的 runtime（加 -f 强制重新拉取）", opts.MaxAge))
	}

	server, secret, err := APIFromYAML(merged)
	if err != nil {
		return res, err
	}
	if server == "" {
		return res, fmt.Errorf("runtime 缺少 external-controller，无法连接 mihomo API")
	}
	if secret == "" {
		res.Warnings = append(res.Warnings, "runtime 未配置 secret，API 将无鉴权暴露")
	}

	// 校验守门：失败时磁盘与运行中的配置都保持原样；没有校验器时跳过但明确提示。
	if target.Bin == "" {
		track.skip("校验配置（已跳过：无 mihomo 可执行文件）")
	} else if err := track.run("校验配置", func() error { return Validate(merged, target) }); err != nil {
		finish()
		return res, err
	}

	var prev []byte
	if err := track.run("写入配置", func() error {
		var e error
		prev, res.Backup, e = backupRuntime()
		if e != nil {
			return e
		}
		if e = writeFileAtomic(RuntimePath(), merged, 0600); e != nil {
			return e
		}
		if !cached {
			saveBuildMeta(buildMeta{
				BuiltAt:   time.Now(),
				Source:    res.Source,
				Remote:    remoteURL,
				LocalHash: localFingerprint(localBytes),
			})
		}
		return nil
	}); err != nil {
		finish()
		return res, err
	}

	c := newAPIClient(merged, opts)
	c.SetTimeout(opts.Timeout)

	reloadErr := track.run("reload 配置", func() error {
		return c.ReloadWithPayload(string(merged), opts.Force)
	})
	if reloadErr != nil && isTimeoutErr(reloadErr) {
		// reload 超时不等于失败：mihomo 可能仍在应用配置。先等它恢复响应。
		window := 2 * opts.Timeout
		if window < 15*time.Second {
			window = 15 * time.Second
		}
		if werr := track.run("等待 mihomo 恢复", func() error { return waitReady(c, window) }); werr == nil {
			res.Warnings = append(res.Warnings,
				fmt.Sprintf("reload 超过 %s 未返回，但 mihomo 已恢复响应：配置很可能已生效（可用 status/group 复核）", opts.Timeout))
			reloadErr = nil
		}
	}
	if reloadErr != nil {
		if rerr := restore(prev, opts, c); rerr != nil {
			finish()
			return res, fmt.Errorf("应用失败: %v；回滚也失败: %w", reloadErr, rerr)
		}
		finish()
		return res, fmt.Errorf("应用失败，已回滚上一版配置: %w", reloadErr)
	}

	c.SetTimeout(5 * time.Second)
	if err := track.run("健康检查", func() error {
		_, e := c.GetConfig()
		return e
	}); err != nil {
		if rerr := restore(prev, opts, c); rerr != nil {
			finish()
			return res, fmt.Errorf("应用后健康检查失败: %v；回滚也失败: %w", err, rerr)
		}
		finish()
		return res, fmt.Errorf("应用后健康检查失败，已回滚上一版配置: %w", err)
	}

	res.Applied = true

	// 配置已生效后再接管启动配置：接管失败不影响运行中的 mihomo，但会带着错误返回，
	// 让用户决定提权重试或改用复制方式。
	takeoverErr := track.run("接管启动配置", func() error {
		return takeover(res, opts, target.Config)
	})
	finish()
	if takeoverErr != nil {
		return res, takeoverErr
	}
	return res, nil
}

// defaultReloadTimeout reload 默认超时：配置大、rule-provider 多时 mihomo 应用很慢。
const defaultReloadTimeout = 60 * time.Second

// isTimeoutErr 判断是否是客户端超时（服务端可能仍在处理）。
func isTimeoutErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "client.timeout")
}

// waitReady 轮询 API，直到 mihomo 恢复响应或超时。
func waitReady(c *client.Client, total time.Duration) error {
	deadline := time.Now().Add(total)
	c.SetTimeout(5 * time.Second)
	defer c.SetTimeout(defaultReloadTimeout)
	for {
		if _, err := c.GetConfig(); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("等待 mihomo 恢复超时（%s）", total)
		}
		time.Sleep(2 * time.Second)
	}
}

// takeover 让 mihomo 的启动配置与 runtime.yaml 同步。
// 已在同步状态时不询问；首次接管且会覆盖现有配置时才请求确认。
func takeover(res *ApplyResult, opts ApplyOptions, configPath string) error {
	if opts.SkipTakeover {
		if !StartupSynced(configPath) {
			w := fmt.Sprintf("%s 与 runtime.yaml 未同步", configPath)
			res.Warnings = append(res.Warnings, w+"（--payload-only：本次只影响运行中的 mihomo）")
			res.NextStep = "runtime.yaml 已生成并已让运行中的 mihomo 生效；想让重启也生效请执行 mihomoctl config apply（不带 --payload-only）"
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
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s 未接管（已拒绝），本次只影响运行中的 mihomo，重启后仍是旧配置", plan.Target))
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
	if target.Bin != "" {
		if err := Validate(data, target); err != nil {
			return err
		}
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
