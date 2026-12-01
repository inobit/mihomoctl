package configctl

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"go.yaml.in/yaml/v3"
)

// buildMeta 记录上一次 runtime.yaml 的构建信息，用于「时间窗内复用」：
// 提权重跑 apply 或短时间内重复 apply 时不必重新下载订阅。
type buildMeta struct {
	BuiltAt   time.Time `yaml:"built_at"`
	Source    string    `yaml:"source"`
	Remote    string    `yaml:"remote,omitempty"`
	LocalHash string    `yaml:"local_hash,omitempty"` // local.yaml 指纹，改了就必须重建
}

func buildMetaPath() string { return filepath.Join(ConfigDir(), "build.yaml") }

func loadBuildMeta() buildMeta {
	var m buildMeta
	data, err := os.ReadFile(buildMetaPath())
	if err != nil {
		return m
	}
	_ = yaml.Unmarshal(data, &m)
	return m
}

func saveBuildMeta(m buildMeta) {
	if data, err := yaml.Marshal(m); err == nil {
		_ = writeFileAtomic(buildMetaPath(), data, 0o600)
	}
}

// localFingerprint 返回 local.yaml 内容的指纹，用于判断是否需要重建。
func localFingerprint(localBytes []byte) string {
	sum := sha256.Sum256(localBytes)
	return hex.EncodeToString(sum[:])
}

// reusableRuntime 判断能否直接复用现有 runtime.yaml：
// 文件存在、订阅地址与 local.yaml 均未变、且距上次构建没超过 maxAge。
func reusableRuntime(localBytes []byte, remoteURL string, maxAge time.Duration) (buildMeta, bool) {
	if maxAge <= 0 {
		return buildMeta{}, false
	}
	runtimeBytes, err := os.ReadFile(RuntimePath())
	if err != nil || len(runtimeBytes) == 0 {
		return buildMeta{}, false
	}
	meta := loadBuildMeta()
	if meta.BuiltAt.IsZero() || meta.Remote != remoteURL {
		return buildMeta{}, false
	}
	if fp := localFingerprint(localBytes); fp != "" && meta.LocalHash != fp {
		return buildMeta{}, false
	}
	if time.Since(meta.BuiltAt) > maxAge {
		return buildMeta{}, false
	}
	return meta, true
}
