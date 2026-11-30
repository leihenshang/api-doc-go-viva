package view

import (
	"os"
	"path/filepath"
	"testing"

	collection "github.com/leihenshang/api-doc-go-share/collection"
	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
)

// 全局变量：读写往返 + 只收启用的变量。
func TestGlobalsFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	file := &collection.EnvFile{Vars: []collection.EnvVar{
		{Name: "host", Value: "https://global.example", Enabled: true},
		{Name: "off", Value: "x", Enabled: false},
	}}
	if err := explorer.SaveGlobalsFile(dir, file); err != nil {
		t.Fatalf("SaveGlobalsFile: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, explorer.GlobalsFileName))
	if err != nil {
		t.Fatalf("文件没写出来：%v", err)
	}
	if len(raw) == 0 {
		t.Fatal("文件是空的")
	}

	back, err := explorer.LoadGlobalsFile(dir)
	if err != nil {
		t.Fatalf("LoadGlobalsFile: %v", err)
	}
	if back.Info.Name != explorer.GlobalsName {
		t.Fatalf("名字应固定为 %q，实际 %q", explorer.GlobalsName, back.Info.Name)
	}
	flat := explorer.LoadGlobals(dir)
	if flat["host"] != "https://global.example" {
		t.Fatalf("启用的变量应进扁平表：%+v", flat)
	}
	if _, exists := flat["off"]; exists {
		t.Fatalf("停用的变量不该进扁平表：%+v", flat)
	}
}

// 优先级：请求 > 集合（环境）> 全局。这里验后两级 —— 环境覆盖全局，同名时以环境为准。
func TestEnvOverridesGlobals(t *testing.T) {
	col, err := explorer.Load(writeCollection(t, "http://127.0.0.1:1"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// 先放一组全局变量
	if err := explorer.SaveGlobalsFile(col.Dir, &collection.EnvFile{Vars: []collection.EnvVar{
		{Name: "host", Value: "https://global", Enabled: true},
		{Name: "only-global", Value: "g", Enabled: true},
	}}); err != nil {
		t.Fatalf("SaveGlobalsFile: %v", err)
	}
	// 再造一个环境，其中有同名 host
	if err := explorer.CreateEnv(col.Dir, "dev"); err != nil {
		t.Fatalf("CreateEnv: %v", err)
	}
	if err := explorer.SaveEnvAll(col.Dir, "dev", []collection.EnvVar{
		{Name: "host", Value: "https://env", Enabled: true},
	}); err != nil {
		t.Fatalf("SaveEnvAll: %v", err)
	}

	m := New(col, "", nil)
	m.applyEnv("dev")

	if got := m.vars["host"]; got != "https://env" {
		t.Fatalf("环境变量应覆盖全局，host = %q", got)
	}
	if got := m.vars["only-global"]; got != "g" {
		t.Fatalf("只有全局里有的变量应可用，only-global = %q", got)
	}

	// 切到「全局变量」时：只剩全局那层
	m.applyEnv(explorer.GlobalsName)
	if got := m.vars["host"]; got != "https://global" {
		t.Fatalf("切到全局时 host 应取全局值，实际 %q", got)
	}
	if m.envName != explorer.GlobalsName {
		t.Fatalf("当前选择应记成全局：%q", m.envName)
	}
}
