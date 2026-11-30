package configctl

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// 远程订阅只提供节点/规则等内容；API、监听、安全相关字段由本地配置掌控。
var remoteIgnoredKeys = map[string]bool{
	"external-controller":              true,
	"external-controller-tls":          true,
	"external-controller-unix":         true,
	"external-controller-pipe":         true,
	"external-controller-routing-mark": true,
	"external-doh-server":              true,
	"external-ui":                      true,
	"external-ui-name":                 true,
	"external-ui-url":                  true,
	"secret":                           true,
	"tls":                              true,
	"port":                             true,
	"socks-port":                       true,
	"mixed-port":                       true,
	"redir-port":                       true,
	"tproxy-port":                      true,
	"ss-config":                        true,
	"vmess-config":                     true,
	"allow-lan":                        true,
	"bind-address":                     true,
	"authentication":                   true,
	"skip-auth-prefixes":               true,
	"lan-allowed-ips":                  true,
	"lan-disallowed-ips":               true,
	"listeners":                        true,
	"tunnels":                          true,
}

// BuildRuntime 将 remote 与 local 合并为 runtime 配置字节。
// 合并顺序：remote 为底，local 覆盖；local 缺失时直接使用 remote。
// 两侧都会剥离 x-mihomoctl 元数据，远程还会丢弃 remoteIgnoredKeys。
func BuildRuntime(local, remote []byte) ([]byte, error) {
	localDoc, err := parseRoot(local, "local")
	if err != nil {
		return nil, err
	}
	remoteDoc, err := parseRoot(remote, "remote")
	if err != nil {
		return nil, err
	}

	for _, doc := range []*yaml.Node{localDoc, remoteDoc} {
		if doc == nil {
			continue
		}
		removeKey(rootMap(doc), metaKey)
	}
	if remoteDoc != nil {
		for key := range remoteIgnoredKeys {
			removeKey(rootMap(remoteDoc), key)
		}
	}

	merged := mergeMapping(rootMap(remoteDoc), rootMap(localDoc))
	out := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{merged}}
	data, err := yaml.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("序列化 runtime 配置失败: %w", err)
	}
	return data, nil
}

func parseRoot(data []byte, name string) (*yaml.Node, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	doc := &yaml.Node{}
	if err := yaml.Unmarshal(data, doc); err != nil {
		return nil, fmt.Errorf("解析 %s 配置失败: %w", name, err)
	}
	root := rootMap(doc)
	if root == nil {
		return nil, fmt.Errorf("%s 配置根节点必须是映射", name)
	}
	return doc, nil
}

// mergeMapping 返回 base 的副本，并将 over 的键覆盖进去。
// map 递归合并；序列与标量整体替换。锚点名在替换时保留，避免悬空 alias。
func mergeMapping(base, over *yaml.Node) *yaml.Node {
	if base == nil {
		base = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	out := cloneNode(base)
	if over == nil || over.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i+1 < len(over.Content); i += 2 {
		key, val := over.Content[i], over.Content[i+1]
		j := keyIndex(out, key.Value)
		if j < 0 {
			out.Content = append(out.Content, cloneNode(key), cloneNode(val))
			continue
		}
		old := out.Content[j+1]
		if old.Kind == yaml.MappingNode && val.Kind == yaml.MappingNode {
			out.Content[j+1] = mergeMapping(old, val)
			continue
		}
		nv := cloneNode(val)
		if old.Anchor != "" && nv.Anchor == "" {
			nv.Anchor = old.Anchor
		}
		out.Content[j+1] = nv
	}
	return out
}

func cloneNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	c := *n
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		c.Content[i] = cloneNode(child)
	}
	return &c
}

func removeKey(m *yaml.Node, key string) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	if i := keyIndex(m, key); i >= 0 {
		m.Content = append(m.Content[:i], m.Content[i+2:]...)
	}
}

// APIFromYAML 从 runtime 配置中读取 API 地址与密钥。
func APIFromYAML(data []byte) (server, secret string, err error) {
	doc, err := parseRoot(data, "runtime")
	if err != nil {
		return "", "", err
	}
	root := rootMap(doc)
	return getString(root, "external-controller"), getString(root, "secret"), nil
}
