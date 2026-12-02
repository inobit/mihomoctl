// Package configctl 负责装配 mihomo 配置：local.yaml（本地基础配置）与远程订阅
// 合并为 runtime.yaml，校验通过后经 API 生效。
package configctl

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

const metaKey = "x-mihomoctl"

// Local 表示用户可编辑的本地配置片段。文件不存在时 Exists 为 false，调用方
// 可以继续走仅远程或仅本地的逻辑，不在这里自动初始化。
type Local struct {
	Exists bool
	Doc    *yaml.Node
}

// 便于测试替换
var (
	geteuid   = os.Geteuid
	lookupUID = user.Lookup
)

var (
	overrideDir string // --config-dir
	rootMode    bool   // --root：真的用 root 自己的配置目录
)

// SetConfigDir 设置 --config-dir 指定的目录（优先级最高）。
func SetConfigDir(dir string) { overrideDir = dir }

// SetRootMode 设置 --root：sudo 下不回退到原用户，而是用 root 自己的目录。
func SetRootMode(v bool) { rootMode = v }

// ConfigDir 返回 mihomoctl 的配置目录。
//
// 优先级：--config-dir > MIHOMOCTL_CONFIG_DIR > 当前身份的家目录。
// 用 sudo 提权时默认回退到发起命令的用户目录，只改配置不会在 /root 生成第二套；
// 需要真正用 root 的目录时加 --root。
func ConfigDir() string {
	dir, _ := resolveConfigDir()
	return dir
}

func resolveConfigDir() (string, string) {
	if overrideDir != "" {
		return overrideDir, "flag"
	}
	if v := os.Getenv("MIHOMOCTL_CONFIG_DIR"); v != "" {
		return v, "env"
	}
	if !rootMode && geteuid() == 0 {
		if su := os.Getenv("SUDO_USER"); su != "" && su != "root" {
			if u, err := lookupUID(su); err == nil && u.HomeDir != "" {
				return filepath.Join(xdgBase(u.HomeDir), "mihomoctl"), "sudo"
			}
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(xdgBase(home), "mihomoctl"), "home"
}

// xdgBase 返回 <home>/.config，或用户显式设置的 XDG_CONFIG_HOME。
func xdgBase(home string) string {
	if v := os.Getenv("XDG_CONFIG_HOME"); v != "" && filepath.Dir(v) != "/root" {
		return v
	}
	return filepath.Join(home, ".config")
}

// LocalPath 返回本地配置片段路径。
func LocalPath() string { return filepath.Join(ConfigDir(), "local.yaml") }

// RuntimePath 返回装配后的 runtime 配置路径；/etc/mihomo/config.yaml 应软链到它。
func RuntimePath() string { return filepath.Join(ConfigDir(), "runtime.yaml") }

// BackupDir 返回历史 runtime 备份目录。
func BackupDir() string { return filepath.Join(ConfigDir(), "backups") }

// LoadLocal 读取本地配置；文件不存在时返回 Exists=false 的空对象。
func LoadLocal() (*Local, error) {
	l := &Local{}
	data, err := os.ReadFile(LocalPath())
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", LocalPath(), err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return l, nil
	}
	l.Exists = true
	l.Doc = &yaml.Node{}
	if err := yaml.Unmarshal(data, l.Doc); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", LocalPath(), err)
	}
	if rootMap(l.Doc) == nil {
		return nil, fmt.Errorf("%s 根节点必须是映射", LocalPath())
	}
	return l, nil
}

// Init 生成最小 local 配置；secret 随机生成一次，已有配置需 force 才覆盖。
func Init(force bool) error {
	path := LocalPath()
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("%s 已存在，如需覆盖请加 --force", path)
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Errorf("生成 secret 失败: %w", err)
	}
	secret := hex.EncodeToString(buf)

	doc := &yaml.Node{}
	src := fmt.Sprintf("x-mihomoctl:\n  remote: \"\"\nexternal-controller: \"127.0.0.1:9090\"\nsecret: %q\nmixed-port: 7890\n", secret)
	if err := yaml.Unmarshal([]byte(src), doc); err != nil {
		return err
	}
	return writeFileAtomic(path, mustMarshal(doc), 0600)
}

// Remote 返回 x-mihomoctl.remote。
func (l *Local) Remote() string {
	if l == nil || rootMap(l.Doc) == nil {
		return ""
	}
	return getString(rootMap(l.Doc), metaKey, "remote")
}

// Server 返回 external-controller。
func (l *Local) Server() string {
	if l == nil || rootMap(l.Doc) == nil {
		return ""
	}
	return getString(rootMap(l.Doc), "external-controller")
}

// Secret 返回 secret。
func (l *Local) Secret() string {
	if l == nil || rootMap(l.Doc) == nil {
		return ""
	}
	return getString(rootMap(l.Doc), "secret")
}

// Bin 返回 x-mihomoctl.bin（mihomo 可执行文件路径）。
func (l *Local) Bin() string { return l.mihomoMeta("bin") }

// Home 返回 x-mihomoctl.mihomo.home（mihomo 工作目录，对应 -d）。
func (l *Local) Home() string { return l.mihomoMeta("home") }

// ConfigFile 返回 x-mihomoctl.mihomo.config（启动配置，对应 -f）。
func (l *Local) ConfigFile() string { return l.mihomoMeta("config") }

// mihomoMeta 读取 x-mihomoctl.mihomo.<key>。
func (l *Local) mihomoMeta(key string) string {
	if l == nil || rootMap(l.Doc) == nil {
		return ""
	}
	return getString(rootMap(l.Doc), metaKey, "mihomo", key)
}

func (l *Local) meta(key string) string {
	if l == nil || rootMap(l.Doc) == nil {
		return ""
	}
	return getString(rootMap(l.Doc), metaKey, key)
}

// SetBin 写入可执行文件路径。
func (l *Local) SetBin(v string) error { return l.setMihomo("bin", v) }

// SetHome 写入工作目录。
func (l *Local) SetHome(v string) error { return l.setMihomo("home", v) }

// SetConfigFile 写入启动配置路径。
func (l *Local) SetConfigFile(v string) error { return l.setMihomo("config", v) }

// setMihomo 写入 x-mihomoctl.mihomo.<key>。
func (l *Local) setMihomo(key, value string) error {
	return l.setNested(value, metaKey, "mihomo", key)
}

// SetRemote 写入订阅地址。
func (l *Local) SetRemote(v string) error { return l.setNested(v, metaKey, "remote") }

// SetServer 写入 API 地址。
func (l *Local) SetServer(v string) error { return l.setScalar("external-controller", v) }

// SetSecret 写入 API 密钥。
func (l *Local) SetSecret(v string) error { return l.setScalar("secret", v) }

func (l *Local) setScalar(key, value string) error {
	if l.Doc == nil {
		l.Doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := rootMap(l.Doc)
	if root == nil {
		return errors.New("local.yaml 根节点必须是映射")
	}
	setScalar(root, key, value)
	return l.save()
}

func (l *Local) setNested(value string, path ...string) error {
	if l.Doc == nil {
		l.Doc = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := rootMap(l.Doc)
	if root == nil {
		return errors.New("local.yaml 根节点必须是映射")
	}
	idx := keyIndex(root, metaKey)
	if idx < 0 {
		root.Content = append(root.Content,
			scalarNode(metaKey), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
		idx = len(root.Content) - 2
	}
	sub := root.Content[idx+1]
	if sub.Kind != yaml.MappingNode {
		sub.Kind, sub.Tag, sub.Content = yaml.MappingNode, "!!map", nil
	}
	// 逐级下钻，最后一级写标量
	for _, key := range path[1 : len(path)-1] {
		child := keyIndex(sub, key)
		if child < 0 {
			sub.Content = append(sub.Content, scalarNode(key), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
			child = len(sub.Content) - 2
		}
		next := sub.Content[child+1]
		if next.Kind != yaml.MappingNode {
			next.Kind, next.Tag, next.Content = yaml.MappingNode, "!!map", nil
			next.Anchor, next.Alias = "", nil
		}
		sub = next
	}
	setScalar(sub, path[len(path)-1], value)
	return l.save()
}

func (l *Local) save() error {
	if err := os.MkdirAll(filepath.Dir(LocalPath()), 0700); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	return writeFileAtomic(LocalPath(), mustMarshal(l.Doc), 0600)
}

func rootMap(doc *yaml.Node) *yaml.Node {
	if doc == nil || len(doc.Content) == 0 {
		return nil
	}
	n := doc.Content[0]
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	return n
}

func keyIndex(m *yaml.Node, key string) int {
	if m == nil {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func scalarNode(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func setScalar(m *yaml.Node, key, value string) {
	idx := keyIndex(m, key)
	if idx >= 0 {
		n := m.Content[idx+1]
		n.Kind, n.Tag, n.Value, n.Content = yaml.ScalarNode, "!!str", value, nil
		n.Anchor, n.Alias, n.Style = "", nil, 0
		return
	}
	m.Content = append(m.Content, scalarNode(key), scalarNode(value))
}

func getString(m *yaml.Node, keys ...string) string {
	n := m
	for _, k := range keys {
		if n == nil || n.Kind != yaml.MappingNode {
			return ""
		}
		i := keyIndex(n, k)
		if i < 0 {
			return ""
		}
		n = n.Content[i+1]
	}
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	return n.Value
}

func mustMarshal(doc *yaml.Node) []byte {
	data, err := yaml.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return data
}

// MaskSecret 将 YAML 中的 secret 值替换为掩码，供 config show 展示。
func MaskSecret(data []byte) ([]byte, error) {
	doc := &yaml.Node{}
	if err := yaml.Unmarshal(data, doc); err != nil {
		return nil, fmt.Errorf("解析配置失败: %w", err)
	}
	root := rootMap(doc)
	if root == nil {
		return data, nil
	}
	if i := keyIndex(root, "secret"); i >= 0 {
		n := root.Content[i+1]
		n.Kind, n.Tag, n.Value = yaml.ScalarNode, "!!str", "******"
		n.Style, n.Content, n.Alias = 0, nil, nil
	}
	return yaml.Marshal(doc)
}
