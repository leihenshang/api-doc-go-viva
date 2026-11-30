package syncengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 口令：设置→读回一致，空串清除，落盘权限 0600。
func TestPassphraseRoundTripAndClear(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)

	if got := SyncPassphrase(); got != "" {
		t.Fatalf("没设过时该是空串，实际 %q", got)
	}
	if err := SetSyncPassphrase("my-secret-pass"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}
	if got := SyncPassphrase(); got != "my-secret-pass" {
		t.Fatalf("读回不一致：%q", got)
	}
	path := filepath.Join(dir, "api-doc-viva", "sync_passphrase")
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("口令文件应存在：%v", err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("口令文件权限应为 0600，实际 %v", info.Mode().Perm())
	}

	// 空串 = 清除
	if err := SetSyncPassphrase(""); err != nil {
		t.Fatalf("清除: %v", err)
	}
	if got := SyncPassphrase(); got != "" {
		t.Fatalf("清除后应为空串，实际 %q", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("清除后文件应删除：%v", err)
	}
	// 重复清除不该报错
	if err := SetSyncPassphrase(""); err != nil {
		t.Fatalf("重复清除: %v", err)
	}
}

// 内容摘要：改任何一项都要变，没改则稳定。
func TestVarHashDetectsChanges(t *testing.T) {
	base := Var{Name: "host", Value: "a", Enabled: true, Secret: false}
	if VarHash(base) != VarHash(base) {
		t.Fatal("同样内容应算出同样摘要")
	}
	cases := map[string]Var{
		"改名":  {Name: "host2", Value: "a", Enabled: true},
		"改值":  {Name: "host", Value: "b", Enabled: true},
		"关闭":  {Name: "host", Value: "a", Enabled: false},
		"加敏感": {Name: "host", Value: "a", Enabled: true, Secret: true},
	}
	for what, v := range cases {
		if VarHash(v) == VarHash(base) {
			t.Fatalf("%s 后摘要没变", what)
		}
	}
}

// 摘要不能泄露明文：sha256 hex 里不该出现原始值。
func TestVarHashHidesPlaintext(t *testing.T) {
	h := VarHash(Var{Name: "token", Value: "super-secret-value", Enabled: true, Secret: true})
	if len(h) != 64 || strings.Contains(h, "super-secret") {
		t.Fatalf("摘要形状不对或泄露明文：%q", h)
	}
}

func TestEnvHash(t *testing.T) {
	if EnvHash("dev") == EnvHash("prod") {
		t.Fatal("不同环境名不该撞摘要")
	}
	if EnvHash("dev") != EnvHash("dev") {
		t.Fatal("同名应稳定")
	}
}
