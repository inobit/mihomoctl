# mihomoctl

mihomoctl 是一个 Mihomo（Clash.Meta）的 CLI 控制工具，通过 RESTful API（`external-controller`）管理代理、查看日志和运行状态。

## 安装

### Go

```bash
go install github.com/inobit/mihomoctl@latest
```

### Scoop (Windows)

```bash
scoop bucket add inosoft https://github.com/inobit/inosoft
scoop install inosoft/mihomoctl
```

或从源码构建：

```bash
git clone https://github.com/inobit/mihomoctl.git
cd mihomoctl
make            # 默认构建当前环境的 ./mihomoctl
make linux      # dist/mihomoctl-linux-amd64
make windows    # dist/mihomoctl-windows-amd64.exe
make all        # 两个交叉编译目标
make clean      # 清理二进制与 dist/
VERSION=1.2.3 make all   # 注入版本号（go ldflags）
```

也可直接 `go build -o mihomoctl .`。

## 配置

```bash
mihomoctl config init                          # 生成最小 local.yaml（含随机 secret）
mihomoctl config set --remote <订阅地址>       # 可选；不设置时 apply 只用 local
mihomoctl config apply                         # local + remote 合并、校验、写 runtime 并生效
```

local 配置保存在 `$XDG_CONFIG_HOME/mihomoctl/local.yaml`（默认 `~/.config/mihomoctl/local.yaml`，0600），
装配后的配置在同目录的 `runtime.yaml`。`local.yaml` 中的 `x-mihomoctl` 段只供 mihomoctl 使用，合并时剥离。

`config apply` 用 mihomo 自带的 `mihomo -t` 校验候选配置，校验失败只报错、不改文件也不 reload；
生效后健康检查失败会自动回滚上一版 runtime（每个 apply 都会把上一版备份到 `backups/`，保留最近 5 份）。

`bin` 只用来做 `mihomo -t` 校验（不参与启动），解析顺序是 local.yaml → 运行中的进程 → PATH：

- local 指定或从运行中进程探测到：正常流程，不额外提示；
- 回退到 PATH：`INFO: 校验使用 PATH 中的 mihomo: /usr/bin/mihomo v1.19.29`；
- 都没有或不可执行：`WARN` 说明原因，并在校验阶段显示“已跳过”，流程继续。

apply 会实时打印每个阶段（解析启动方式 / 下载订阅 / 合并 / 校验 / 写盘 / reload / 健康检查 / 接管）：
终端里显示旋转点阵 spinner，完成后变 ✓/✗ 并附耗时（不足 0.1s 的不显示），最后给出一行结论
（完成 / 部分完成 / 失败）与耗时汇总。
reload 默认超时 60s（`--timeout` 可调）：超时后不会立刻回滚，而是先轮询 API 等待 mihomo 恢复响应，
恢复则按成功处理并给出 WARN（配置大、rule-provider 多时 mihomo 应用本身就很慢）。

环境变量覆盖：`MIHOMO_SERVER` / `MIHOMO_SECRET` / `MIHOMO_REMOTE` / `MIHOMO_BINARY` / `MIHOMO_HOME` / `MIHOMO_STARTUP_CONFIG`。

### 配置目录与提权

```
--config-dir  >  MIHOMOCTL_CONFIG_DIR  >  当前身份的家目录（$XDG_CONFIG_HOME 或 ~/.config）
```

用 `sudo` 时会自动回退到**发起命令的用户**的目录，不会在 `/root` 下再生成一套配置；
创建的文件与软链属主也会改回该用户（后续普通用户可直接读写自己的配置），需要真的用 root 的目录与属主时加 `--root`。

推荐只提权接管这一步（装配与生效都用普通用户）：

```bash
mihomoctl config apply                        # 用户身份完成装配与生效
sudo mihomoctl config adopt --run             # 只提权接管启动配置
```

Windows：gsudo（本人为管理员）会沿用当前用户的环境，通常无需额外参数；用 `runas` 或管理员账号切换时
`%USERPROFILE%` 会变，用 `--config-dir` 指定即可。另外 `mihomo` 自身优先用
`%USERPROFILE%\.config\mihomo`，不存在时才回退 `XDG_CONFIG_HOME`，两边不一致时请在 `local.yaml` 里
显式写 `x-mihomoctl.home/config`。

### 启动方式（bin / home / config）

`apply`、`link`、`rollback` 都需要知道 mihomo 的启动方式，顺序为：

```
--bin / --home / --config   >   环境变量 MIHOMO_BINARY / MIHOMO_HOME / MIHOMO_STARTUP_CONFIG
   >   local.yaml 的 x-mihomoctl 段   >   运行中进程探测（/proc 的 -d/-f）   >   PATH 查找 bin
```

- `home`（`-d`）必须确定，cache/geo/provider 都在里面；
- `config`（`-f`）缺省为 `<home>/config.yaml`；
- 探测失败 → **直接报错，不下载、不写盘**（pre-check）；
- 进程探测：Linux 读 `/proc/<pid>/cmdline`；Windows 先走 WMI（`Get-CimInstance Win32_Process`，失败回退 `wmic`）拿 `ExecutablePath`/`CommandLine`，
  读不到时（SYSTEM 服务的命令行需要管理员权限）改读**服务注册表里的启动命令**：直接注册的 `mihomo.exe` 解析它的参数，
  WinSW 封装的 wrapper 则解析同目录 `<name>.xml` 的 `<arguments>`（`%BASE%` 展开为 wrapper 目录）；
- 同一进程内只探测一次（Windows 起 PowerShell 有开销）；Scoop shim 会多一层进程，会自动选取带 `-d`/`-f` 的真实进程；
- local 与运行中进程不一致、或进程使用了自定义 `-f` → WARN 说明本次只影响运行中的实例。

写入 local 的方式：

```bash
mihomoctl config set --bin /usr/local/bin/mihomo --home /etc/mihomo
mihomoctl config set --config /data/custom.yaml   # 启动命令用了自定义 -f 时
```

`mihomoctl config show` 会打印当前解析出的 bin/home/config 及来源（local/flag/process/derived）。
`MIHOMOCTL_NO_PROBE=1` 可关闭**进程探测**（仍会回退到 PATH 查找校验器）。

### 首次接管启动配置

第一次 `config apply` 会接管 `<home>/config.yaml`（或 `-f` 指定的文件）：
提示确认后原地备份原文件，再建软链指向 `runtime.yaml`，随后 reload 生效。

```
mihomoctl config init
mihomoctl config set --remote <订阅地址>
mihomoctl config set --bin /usr/local/bin/mihomo --home /etc/mihomo   # 未运行时必须声明
mihomoctl config apply            # 提示接管 → y/N 确认
```

先写 runtime.yaml 再建软链，所以不会出现软链指向空文件导致 mihomo 起不来的情况；
之后的 apply 不再询问。默认就是软链；`--link-mode copy` 是显式选择，直接覆盖启动配置、不再询问。

软链需要权限：Linux 写 home 目录需 root，Windows 需管理员或开发者模式。**不会静默降级**，
失败时提示二选一：

1. 提权重跑（带 `MIHOMOCTL_CONFIG_DIR`，sudo 后仍用同一套配置）：
   `sudo env MIHOMOCTL_CONFIG_DIR=<dir> mihomoctl config apply --yes`
2. 改用复制方式写入原配置文件（保持原文件名，每次 apply 重写内容）：
   `mihomoctl config apply --link-mode copy`

重复 apply 不必每次重新下载订阅：默认 10 分钟时间窗内复用已有 `runtime.yaml`；
只要 `local.yaml` 或订阅地址变化就会自动重建，`-f/--force` 忽略时间窗强制刷新。相关参数：

```
mihomoctl config apply --yes                 # 非交互环境：自动确认接管
mihomoctl config apply -f                    # 强制重新下载并重新装配
mihomoctl config apply --max-age 0           # 禁用时间窗复用
mihomoctl config apply --timeout 120s        # reload 超时（默认 60s）
mihomoctl config apply --force-inbound       # 同时重建全部入站监听
mihomoctl config apply --payload-only        # 只让运行中的 mihomo 生效，不动启动配置
mihomoctl config apply --link-mode copy      # 复制模式（Windows / 无 root 时用）
mihomoctl config adopt                       # 只做接管（默认软链），打印需要执行的命令
mihomoctl config adopt --run                 # 直接执行接管（需相应权限）
```

mihomoctl 不管理 mihomo 的 service；重启能否读到新配置取决于你的启动命令是否指向
`<home>/config.yaml`（或接管后的 `-f` 文件）。

## 命令

`mihomoctl -h` 输出完整命令树（含嵌套子命令、参数与说明）；子命令 `-h` 保持各自帮助。

### 交互式切换节点

```bash
mihomoctl group
```

列出策略组 → 选组 → 列出节点和延迟 → 选节点 → 切换。

- `↑↓/jk` 导航
- 数字键直接跳转
- `Tab` 切换过滤/全部
- `t` 测速
- `Esc` 回退 / 退出

### 代理模式

```bash
mihomoctl mode                     # 查看当前模式
mihomoctl mode set                 # 交互式选择
mihomoctl mode set global          # 直接切换（rule/global/direct）
```

### 连接管理

```bash
mihomoctl connection list          # 交互式连接页面
```

- `/` 搜索：空格分隔多个词做 AND 过滤，匹配 ID/来源/目标/链路（策略视图匹配类型/名称/连接数/链路）；`Enter` 保留结果、`Esc` 清除、`Ctrl+U` 清空输入
- `r` 手动刷新
- `a` 开关自动刷新（默认 5s）
- `d` 关闭当前选中（策略视图下：断开经过该策略的全部连接）
- `D` 关闭全部
- `Tab`/`v` 在「连接列表」与「按策略聚合」视图间切换（搜索条件在两个视图都生效）

策略聚合视图按链路 `chains` 聚合：一条连接同时计入其经过的每一层策略/节点，
中间策略的数量含下级；断开时按连接 ID 去重，重叠不影响结果。

### 快捷切换

```bash
mihomoctl switch "<policy A>" "<policy B>"
```

### 运行状态

```bash
mihomoctl                         # 常驻面板（类似 top，默认 5s 刷新）
mihomoctl --interval 2s           # 指定刷新频率
mihomoctl --once                  # 只输出一次
mihomoctl status                  # 同上，一次性输出
```

常驻面板按键：`q`/`Esc` 退出、`p`/空格 暂停刷新、`r` 立即刷新；底部显示更新时间与刷新间隔。

以面板形式展示（终端宽度足够时两列排布，非终端退化为纯文本）：

| 面板 | 内容 |
|---|---|
| 流量 | 实时上传/下载速率、累计流量 |
| 连接 / 内存 | 活跃连接数、本次上下行总量、内存占用、日志级别 |
| 入口 | mixed/http/socks/redir/tproxy 端口、allow-lan、bind、TUN 设备与 auto-route |
| 网络 | 嗅探、TCP 并发、进程匹配模式、出口网卡 |
| 节点 | 节点数、策略组数、provider 数量与节点总数 |
| 规则 | 规则条数、规则集数量与条目总数、控制器地址 |

标题行显示版本、模式、TUN 状态、ipv6 与策略组数量。

### 日志

```bash
mihomoctl log                   # info 级别
mihomoctl log -l debug          # debug 级别
mihomoctl log -l error          # 仅错误
```

交互式终端下进入日志页：`/` 输入搜索词，空格分隔多个词做 AND 过滤，匹配时间/级别/消息所有列；
输入时实时过滤，`Enter` 退出输入但保留结果，`Esc` 撤销搜索；无搜索时 `Esc`/`q` 退出。
`↑↓/jk` 浏览、`G` 跟随最新。输出被重定向时仍按行流式打印。

### 规则

```bash
mihomoctl rule list
```

### DNS

```bash
mihomoctl dns flush             # 清除 DNS 缓存
```

### 订阅 (providers)

```bash
mihomoctl provider list                  # 列出 proxy-providers（默认）
mihomoctl provider list --rule           # 列出 rule-providers
mihomoctl provider update                # 强制拉取全部 proxy providers（等同 --all）
mihomoctl provider update <name>         # 强制拉取指定 proxy provider
mihomoctl provider update <name> --rule  # 强制拉取指定 rule provider
```

子命令默认作用于 proxy providers，`--rule` 切到 rule providers，`--proxy` 仅用于显式声明（与 `--rule` 同时给出会报错）。
只处理真正从外部拉取的 provider（vehicle 为 `HTTP`/`File`）；mihomo 由策略组、内联节点派生的 `Compatible`/`Inline` provider（含 `default`）不列出也不更新。
`update` 走 `PUT /providers/{proxies|rules}/{name}`，绕过配置里的 `interval` 定时器，同步执行（超时放宽到 120s）。
多个 provider 会并发拉取（上限 4），每项一行 spinner + 已耗时，完成变 `✓` 并给出总耗时；输出被重定向时降级为逐行打印。

### 重载配置

```bash
mihomoctl reload                        # 重载 mihomo 启动时的配置文件
mihomoctl reload -f /etc/mihomo/config.yaml # 重载指定配置文件（绝对路径）
mihomoctl reload --force                # 同时重建全部入站监听
```

进程内热重载，不重启 mihomo；但会重建代理/规则/Provider 与 TUN，已有连接会断。
`reload` 只做重载，不重新生成配置；重新装配请用 `mihomoctl config apply`。

### TUN

```bash
mihomoctl tun                   # 查看 TUN 状态
mihomoctl tun on                # 开启 TUN
mihomoctl tun off               # 关闭 TUN
```

### 配置管理

```bash
mihomoctl config init [--force]             # 生成最小 local.yaml
mihomoctl config set --remote <url>        # 也支持 --server / --secret（-p 交互式输入）
mihomoctl config show                       # 展示当前 runtime.yaml（secret 脱敏）
mihomoctl config apply [-f] [--max-age 10m] [--remote <url>] [--force-inbound] [--payload-only] [--yes] [--link-mode auto|symlink|copy]
mihomoctl config adopt [--run] [--bin --home --config] [--link-mode auto|symlink|copy]
mihomoctl config rollback [备份文件] [--link-mode copy] [--payload-only]   # 回滚 runtime（默认最新备份）
```

`rollback` 默认只替换 `runtime.yaml`：软链会自动跟随，不需要其他动作。
用 copy 方式接管的，回滚时同样加 `--link-mode copy`，才会一并改写启动配置。

```bash
```

## 注意事项

- 提示信息统一为 `INFO:` / `WARN:` / `ERROR:`，成功结果用 `✓`；表格与配置正文不加前缀；TTY 下 header 着色，`NO_COLOR=1` 可关闭
- 所有运行时修改（`mode set`、`switch`、`tun on/off`）均为临时修改，不会写入 mihomo 的配置文件，重启后恢复
- `reload` 会读取配置文件并应用（进程内热重载），会重建代理/规则/TUN，已有连接会断
- 测速默认使用 `https://www.gstatic.com/generate_204`，超时 5000ms
