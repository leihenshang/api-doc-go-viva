package syncengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBindRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := BindInfo{
		Linked: true, ServerURL: "http://127.0.0.1:9090", ProjectID: 7,
		Mode: ModeManual, Cursor: 42, GlobalCursor: 9, Token: "pat-abc",
	}
	if err := SaveBind(dir, want); err != nil {
		t.Fatalf("SaveBind: %v", err)
	}

	got, err := LoadBind(dir)
	if err != nil {
		t.Fatalf("LoadBind: %v", err)
	}
	if !got.Linked || got.ServerURL != want.ServerURL || got.ProjectID != 7 ||
		got.Mode != ModeManual || got.Cursor != 42 || got.GlobalCursor != 9 {
		t.Fatalf("读回不一致：%+v", got)
	}
	if got.Token != "pat-abc" {
		t.Fatalf("令牌应能读回内存：%q", got.Token)
	}
	if !IsLinked(dir) {
		t.Fatal("应判定为已关联")
	}
}

// 令牌不能以明文出现在文件里（口令未配置时 secrets 透传，但字段仍叫 tokenEnc，
// 保证读取路径统一；这里只断言「json 里没有 token 字段」）。
func TestSaveBindNeverWritesPlainTokenField(t *testing.T) {
	dir := t.TempDir()
	if err := SaveBind(dir, BindInfo{Linked: true, ServerURL: "http://x", ProjectID: 1, Token: "secret-token"}); err != nil {
		t.Fatalf("SaveBind: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, BindFileName))
	if err != nil {
		t.Fatalf("读文件: %v", err)
	}
	if strings.Contains(string(raw), `"token":`) {
		t.Fatalf("明文令牌不该落盘：\n%s", raw)
	}
}

// 未绑定返回零值且 IsLinked 为假；解绑后密文要清空。
func TestUnbindClearsToken(t *testing.T) {
	dir := t.TempDir()
	if IsLinked(dir) {
		t.Fatal("没有绑定文件时不该判定为已关联")
	}
	if _, err := LoadBind(dir); err == nil {
		t.Fatal("没有文件时应返回错误（调用方按零值处理）")
	}

	if err := SaveBind(dir, BindInfo{Linked: true, ServerURL: "http://x", ProjectID: 1, Token: "tok"}); err != nil {
		t.Fatalf("SaveBind: %v", err)
	}
	// 解绑：Linked=false 且不带 Token
	if err := SaveBind(dir, BindInfo{}); err != nil {
		t.Fatalf("解绑: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, BindFileName))
	if strings.Contains(string(raw), "tokenEnc") {
		t.Fatalf("解绑后密文该清空：\n%s", raw)
	}
	if IsLinked(dir) {
		t.Fatal("解绑后不该判定为已关联")
	}
}

// 空值/非法 mode 一律归一成 auto。
func TestModeOf(t *testing.T) {
	cases := map[string]string{
		"":          ModeAuto,
		"auto":      ModeAuto,
		"manual":    ModeManual,
		"mirror":    ModeMirror,
		"whatever":  ModeAuto,
		"  manual ": ModeManual,
	}
	for in, want := range cases {
		if got := ModeOf(in); got != want {
			t.Fatalf("%q → %q，期望 %q", in, got, want)
		}
	}
}

// 设备 ID 幂等：同一个配置目录下多次读必须一致，且形如 dev-<16 hex>。
func TestDeviceIDIsStable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	first := DeviceID()
	if !strings.HasPrefix(first, "dev-") || len(first) != 4+16 {
		t.Fatalf("设备 ID 形状不对：%q", first)
	}
	if second := DeviceID(); second != first {
		t.Fatalf("两次读不一致：%q vs %q", first, second)
	}
}
