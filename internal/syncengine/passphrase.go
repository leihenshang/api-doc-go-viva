package syncengine

// 同步口令与内容摘要。
//
// 口令是 secret 变量值的加密密钥（由用户记住，跨机器可用）。Wails 版优先写系统钥匙串、
// 不可用时退回配置目录的 0600 文件；viva 没有钥匙串抽象，只保留后者 —— 与 Wails 的
// fallback 分支语义一致（含「空串 = 清除口令」）。

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/leihenshang/api-doc-go-viva/internal/settings"
)

// SyncPassphrase 读本机的同步口令；没设过返回空串（= 不同步 secret 值）。
func SyncPassphrase() string {
	p := syncPassphrasePath()
	if p == "" {
		return ""
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// SetSyncPassphrase 设置口令，传空串表示清除。
func SetSyncPassphrase(pass string) error {
	p := syncPassphrasePath()
	if p == "" {
		return fmt.Errorf("无法定位配置目录")
	}
	if pass == "" {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(pass), 0o600)
}

// syncPassphrasePath 是口令文件路径（与 settings.json 同目录）。
func syncPassphrasePath() string {
	dir, err := settings.Dir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "sync_passphrase")
}

// EnvHash 是环境条目的内容摘要，做推送脏检测用。
func EnvHash(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}

// VarHash 是变量条目的内容摘要。secret 值以**本地明文**参与摘要（摘要不泄露明文）：
// 改名 / 改值 / 启停 / 敏感标记变化都会触发重推。
func VarHash(v Var) string {
	raw := fmt.Sprintf("%s\x00%v\x00%v\x00%s", v.Name, v.Enabled, v.Secret, v.Value)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
