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

环境变量覆盖：`MIHOMO_SERVER` / `MIHOMO_SECRET` / `MIHOMO_REMOTE` / `MIHOMO_BINARY` / `MIHOMO_HOME` / `MIHOMO_STARTUP_CONFIG`。

### 首次接管 mihomo 的启动配置

第一次 `config apply` 会自动接管 mihomo 读取的配置文件（Linux 默认 `/etc/mihomo/config.yaml`），
让重启后也用 mihomoctl 装配的配置：

```
mihomoctl config init            # 生成 local.yaml
mihomoctl config set --remote <订阅地址>
mihomoctl config apply           # 提示接管 → y/N 确认
```

确认后流程固定为：写 runtime.yaml → 原文件原地备份（`config.yaml.bak-<时间>`）→ 建软链 → reload 生效。
因为 runtime.yaml 先落地再建软链，不会出现软链指向空文件、mihomo 重启起不来的情况；
之后的 apply 不再询问。

软链需要权限：Linux 写 `/etc` 需 root，Windows 需管理员或开发者模式。**不会静默降级**，
失败时会提示二选一：

1. 提权重跑（带入 `MIHOMOCTL_CONFIG_DIR`，sudo 后仍用同一套配置）：
   `sudo env MIHOMOCTL_CONFIG_DIR=<dir> mihomoctl config apply --yes`
2. 改用复制方式写入原配置文件（保持原文件名，每次 apply 重写内容）：
   `mihomoctl config apply --link-mode copy`

重复 apply 不必每次重新下载订阅：默认 10 分钟时间窗内直接复用已有 `runtime.yaml`，
窗口外或订阅地址变化才重新拉取；`-f/--force` 忽略时间窗强制刷新。相关参数：

```
mihomoctl config apply --yes                 # 非交互环境：自动确认接管
mihomoctl config apply -f                    # 强制重新下载并重新装配
mihomoctl config apply --max-age 0           # 禁用时间窗复用
mihomoctl config apply --force-inbound        # 同时重建全部入站监听
mihomoctl config apply --payload-only        # 只对当前进程生效，不动启动配置
mihomoctl config apply --link-mode copy      # 复制模式（Windows / 无 root 时用）
mihomoctl config link                        # 只做接管，打印需要执行的命令
mihomoctl config link --run                  # 直接执行接管（需相应权限）
```

mihomoctl 不管理 mihomo 的 service 文件，systemd / Windows 服务里的 `ExecStart` 不用改，
只需启动配置路径指向 runtime.yaml 即可（默认路径或 `-f`/`-d` 指向的位置）。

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

- `r` 手动刷新
- `a` 开关自动刷新（默认 5s）
- `d` 关闭当前选中（策略视图下：断开经过该策略的全部连接）
- `D` 关闭全部
- `Tab`/`v` 在「连接列表」与「按策略聚合」视图间切换

策略聚合视图按链路 `chains` 聚合：一条连接同时计入其经过的每一层策略/节点，
中间策略的数量含下级；断开时按连接 ID 去重，重叠不影响结果。

### 快捷切换

```bash
mihomoctl switch "<policy A>" "<policy B>"
```

### 运行状态

```bash
mihomoctl                         # 无参数即显示完整运行状态
mihomoctl status                  # 同上
```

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
mihomoctl config link [--run] [--link-mode auto|symlink|copy]
mihomoctl config rollback [备份文件] [--payload-only] [--force]
```

## 注意事项

- 提示信息统一为 `INFO:` / `WARN:` / `ERROR:`，成功结果用 `✓`；表格与配置正文不加前缀；TTY 下 header 着色，`NO_COLOR=1` 可关闭
- 所有运行时修改（`mode set`、`switch`、`tun on/off`）均为临时修改，不会写入 mihomo 的配置文件，重启后恢复
- `reload` 会读取配置文件并应用（进程内热重载），会重建代理/规则/TUN，已有连接会断
- 测速默认使用 `https://www.gstatic.com/generate_204`，超时 5000ms
