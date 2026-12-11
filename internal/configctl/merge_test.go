package configctl

import (
	"strings"
	"testing"
)

func TestBuildRuntimeLocalWinsAndStripsMeta(t *testing.T) {
	local := []byte(`x-mihomoctl:
  remote: https://example.invalid/sub
secret: local-secret
external-controller: 127.0.0.1:9090
mixed-port: 7890
dns:
  enable: true
  nameserver: [local]
`)
	remote := []byte(`secret: remote-secret
external-controller: 0.0.0.0:9999
mixed-port: 1111
proxies:
  - name: node1
    type: direct
dns:
  enable: false
  nameserver: [remote]
`)

	out, err := BuildRuntime(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"node1", "local-secret", "127.0.0.1:9090", "mixed-port: 7890", "enable: true", "nameserver: [local]"} {
		if !strings.Contains(s, want) {
			t.Errorf("runtime 缺少 %q:\n%s", want, s)
		}
	}
	for _, unwanted := range []string{"x-mihomoctl", "remote-secret", "0.0.0.0:9999", "mixed-port: 1111", "nameserver: [remote]"} {
		if strings.Contains(s, unwanted) {
			t.Errorf("runtime 不应包含 %q:\n%s", unwanted, s)
		}
	}
}

func TestBuildRuntimeKeepsRemoteListeners(t *testing.T) {
	remote := []byte(`proxies:
  - name: node1
    type: direct
listeners:
  - name: us1
    type: mixed
    port: 7891
    listen: 127.0.0.1
    proxy: node1
tunnels:
  - network: tcp
    address: 127.0.0.1:8080
    target: example.com:80
`)
	out, err := BuildRuntime(nil, remote)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"listeners:", "name: us1", "port: 7891", "proxy: node1"} {
		if !strings.Contains(s, want) {
			t.Errorf("runtime 缺少 %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "tunnels:") {
		t.Errorf("runtime 不应包含 tunnels:\n%s", s)
	}
}

func TestBuildRuntimeLocalOnly(t *testing.T) {
	local := []byte("x-mihomoctl:\n  remote: https://example.invalid/sub\nmixed-port: 7890\n")
	out, err := BuildRuntime(local, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "x-mihomoctl") {
		t.Fatalf("元数据未剥离:\n%s", s)
	}
	if !strings.Contains(s, "mixed-port: 7890") {
		t.Fatalf("本地配置丢失:\n%s", s)
	}
}

func TestBuildRuntimeKeepsAnchors(t *testing.T) {
	remote := []byte("base: &b\n  a: 1\nuse:\n  <<: *b\n  c: 3\n")
	local := []byte("extra: 2\n")
	out, err := BuildRuntime(local, remote)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "&b") || !strings.Contains(s, "*b") {
		t.Fatalf("锚点/别名丢失:\n%s", s)
	}
	if !strings.Contains(s, "extra: 2") {
		t.Fatalf("本地字段丢失:\n%s", s)
	}
}
