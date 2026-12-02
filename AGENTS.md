# AGENTS.md

## 项目目标

`mihomoctl` — Mihomo (Clash Meta) 的 Go CLI + TUI 控制工具，通过 RESTful API 实现状态查看、代理切换、测速、配置装配与连接管理。无参启动显示运行状态；策略组交互选择走 `mihomoctl group`；支持 `cobra` 子命令直调。

## 源码结构

```
mihomoctl/
├── main.go                   # 入口：从 local.yaml 取 server/secret 默认值 + viper + cmd.Execute()
├── Makefile                  # 默认当前环境构建；linux/windows 交叉编译到 dist/
├── cmd/                      # cobra 命令
│   ├── root.go               # 根命令（无参=常驻面板）+ 全局 flag（--once/--interval/--config-dir/--root）
│   ├── help.go               # 根 -h 打印完整命令树（含嵌套子命令与参数）
│   ├── group.go              # group：交互式策略组 → 节点
│   ├── config.go             # config init/set/show/adopt/apply/rollback
│   ├── mode.go               # mode / mode set + newClient() 工厂
│   ├── status.go             # status 一次性输出；无参走常驻面板（--once 关闭，--interval 默认 5s）
│   ├── connection.go         # connection list + switch <group> <node>
│   ├── log.go                # log（TTY 进 TUI，非 TTY 流式输出）
│   ├── dns.go                # dns flush
│   ├── reload.go             # reload [-f file] [--force]（纯 reload，不重新装配）
│   ├── tun.go                # tun [on|off|status]
│   ├── provider.go           # provider list/update [--proxy|--rule]
│   └── rule.go               # rule list
└── internal/
    ├── client/client.go      # HTTP 客户端（API 封装 + StreamLogEntries + payload reload）
    ├── model/model.go        # 数据结构（GroupInfo/ProxyInfo/DelayHistory 等）
    ├── configctl/            # local + remote → runtime 装配
    │   ├── config.go         # local.yaml 读写与 init
    │   ├── merge.go          # yaml.Node 合并、剥离 x-mihomoctl
    │   ├── apply.go          # pre-check、下载、mihomo -t 校验、原子写、备份、生效/回滚
    │   ├── takeover.go      # 软链/复制接管启动配置、LinkError、SyncStartup
    │   ├── build.go         # 时间窗复用的构建记录
    │   ├── target.go         # 解析 bin/home/config（flag>env>local>进程>PATH）
    │   └── util.go           # 原子写文件
    ├── status/status.go      # 状态采集与面板渲染（一次性/常驻共用）
    ├── ui/messages.go        # INFO/WARN/ERROR/OK 前缀与 TTY 着色
    └── interact/
        ├── interact.go       # 策略组/节点选择与测速触发
        ├── selector.go       # SelectModel 通用选择器（bubbletea, t 测速）
        ├── progress.go       # RunTasks 通用并发任务进度
        ├── connection.go     # connectionModel 连接列表 TUI（/ 搜索、按策略聚合）
        └── log.go            # 日志 TUI（/ 搜索、空格分词 AND、跨所有列）
```

- `internal/client` 唯一 HTTP 封装，`cmd/mode.go:newClient()` 唯一工厂
- `internal/configctl` 唯一配置装配入口：`x-mihomoctl.remote` 合并时剥离，校验用 `mihomo -t -f -`，校验失败不改文件；生效走 payload reload + 健康检查，失败回滚上一版
- 进程探测（`target.go` + `detect_windows.go`）：Linux 读 `/proc`；Windows 先 WMI 拿 CommandLine，读不到（SYSTEM 服务需管理员）则读服务注册表 ImagePath：直接注册的 mihomo 解析参数，WinSW wrapper 解析同目录 XML 的 `<arguments>`（`%BASE%`=wrapper 目录）；结果 `sync.Once` 缓存；切分/JSON/XML/`%VAR%` 展开都有纯函数单测
- `bin` 只作为校验器（`bin -t`），不参与启动；local.yaml 里位于 `x-mihomoctl.mihomo.{bin,home,config}`；解析顺序 local → 运行中进程 → PATH；PATH 来源会打印「校验使用 PATH 中的 mihomo: …」，local/进程来源静默；全无或不可执行则 WARN 并在校验阶段标记“已跳过”；`MIHOMOCTL_NO_PROBE=1` 只关闭进程探测
- 启动方式解析（`target.go`）：`ResolveTarget` 按 flag > env > local(`x-mihomoctl.bin/home/config`) > 进程(/proc -d/-f) > PATH 取；缺 bin/home 或 bin 不可执行 → 直接报错（pre-check，不下载不写盘）；`config` 缺省 `<home>/config.yaml`；`MIHOMOCTL_NO_PROBE=1` 关闭探测
- 接管启动配置（`takeover.go`，命令名 `config adopt`）：`PlanTakeover(config)` 判定 Already/Missing/File/Symlink/CopyManaged，`Execute` 默认只试软链，权限不足返回 `LinkError`（**不静默降级**，由 cmd 提示提权或 `--link-mode copy`）；copy 模式由 flag 显式触发，不询问；必须**先写 runtime.yaml 再接管**，否则软链指向空文件会让 mihomo 起不来
- `rollback` 默认只回滚 runtime.yaml（软链自动跟随）；显式 `--link-mode copy` 才用 `WriteStartup` 改写启动配置。不再用状态文件判断模式
- apply 分阶段执行并通过 `OnPhase/OnPhaseDone` 回调输出进度与耗时（`PhaseTiming`）；reload 超时（`--timeout`，默认 60s）不立即回滚，先用 `waitReady` 轮询确认服务是否恢复
- `build.go` 记录构建时间/来源/订阅地址/local.yaml 指纹：时间窗（`--max-age`，默认 10m）内且 local 未变才复用 runtime，`-f` 强制刷新；`--force-inbound` 才是 PUT /configs?force=true
- 首次 `config apply` 会交互确认接管（`y/N`），备份原文件后建软链；之后 apply 不再询问；非交互环境需 `--yes`，只更新运行中的实例用 `--payload-only`
- 配置目录解析（`config.go:ConfigDir`）：`--config-dir` > `MIHOMOCTL_CONFIG_DIR` > 当前身份家目录；sudo 下默认回退到 `SUDO_USER` 的家目录，`--root` 反向（真用 root 目录与属主）；`writeFileAtomic`/`linkAtomic` 会按 `SUDO_UID/SUDO_GID` 把新建文件、目录、软链的属主改回原用户
- `config adopt` 只做接管（默认软链，`--link-mode copy` 直接覆盖）：默认打印命令，`--run` 才写入；`MIHOMOCTL_CONFIG_DIR` 可显式指定配置目录（sudo 提权后复用同一套配置）
- `internal/interact` 负责所有 bubbletea 交互，`selector.go:Update` 处理 `speedTestResultMsg`，日志过滤在 `log.go:logMatches`
- 提示统一走 `internal/ui`；表格/配置正文不加前缀，`NO_COLOR=1` 可关闭颜色
- 状态面板（`internal/status`）用原生 ANSI + 手绘边框，不依赖 lipgloss（其背景色查询在部分终端会挂起）；宽度按 runewidth 计算，CJK/ANSI 都有对应 helper 与测试
- `mihomoctl` 无参默认进入常驻面板（`internal/interact/dashboard.go`）；`--once` 一次性输出，`--interval` 控制刷新（默认 5s），`status` 子命令等价于一次性
- 需要「多条慢操作并行 + 进度」时用 `interact.RunTasks(tasks, opts)`，不要另写 spinner

## 常用命令

```bash
make / make linux / make windows / make all  # 构建（默认当前环境）
go test ./...                 # 测试
go vet ./...                  # 检查

./mihomoctl                   # 常驻状态面板（--once 只输出一次）
./mihomoctl group             # 交互式：选策略组 → 选节点（t 测速）
./mihomoctl config init       # 生成 local.yaml
./mihomoctl config set --remote <url>        # 也支持 --server/--secret/--bin/--home/--config
./mihomoctl config apply [--yes] [-f] [--payload-only]  # 装配 + 校验 + 接管 + 生效
./mihomoctl config show       # 查看 runtime.yaml（secret 脱敏）
./mihomoctl config adopt [--run] [--link-mode] # 只做启动配置接管
./mihomoctl config rollback [备份文件] [--payload-only]
./mihomoctl mode [set <mode>] # 查看/切换模式 (rule/global/direct)
./mihomoctl switch <group> <node> # 直切节点
./mihomoctl connection list   # 连接列表
./mihomoctl log               # 实时日志（/ 搜索，空格分词 AND）
./mihomoctl rule list         # 规则列表
./mihomoctl dns flush         # 清 DNS 缓存
./mihomoctl reload [-f file]  # 纯 reload，不重新装配
./mihomoctl tun [on|off]      # 查看/开关 TUN
./mihomoctl provider list      # 列出 providers（默认 proxy，--rule 切 rule）
./mihomoctl provider update [name] [--rule] # 不指定名称=全部
```

`mihomoctl -h` 输出完整命令树；`config apply` 首次会提示接管 mihomo 启动配置（软链优先，失败降级复制），接管后重启也生效。
