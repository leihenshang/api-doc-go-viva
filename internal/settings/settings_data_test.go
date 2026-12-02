package settings

import (
	"path/filepath"
	"testing"
)

// withGoos 临时把平台切成 target，用例结束后还原：goos 是包级变量，串了会污染别的用例。
func withGoos(t *testing.T, target string) {
	t.Helper()
	old := goos
	goos = target
	t.Cleanup(func() { goos = old })
}

// TestDataDirPerPlatform 三端各自落在哪：Linux ~/.local/share、Windows %LOCALAPPDATA%
// （为空时退回 AppData\Local）、macOS Application Support。
//
// 这条用例存在的理由：runtime.GOOS 是编译期常量，以前 Windows / macOS 两个分支在任何
// CI 上都跑不到（永远走 default），路径写错了也发现不了。
func TestDataDirPerPlatform(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("LOCALAPPDATA", "")

	cases := []struct {
		goos string
		want string
	}{
		{"linux", filepath.Join(home, ".local", "share", "api-doc-viva")},
		{"windows", filepath.Join(home, "AppData", "Local", "api-doc-viva")},
		{"darwin", filepath.Join(home, "Library", "Application Support", "api-doc-viva")},
	}
	for _, tc := range cases {
		withGoos(t, tc.goos)
		got, err := DataDir()
		if err != nil {
			t.Fatalf("%s: DataDir: %v", tc.goos, err)
		}
		if got != tc.want {
			t.Errorf("%s 的数据目录 = %q，期望 %q", tc.goos, got, tc.want)
		}
	}
}

// TestDataDirWindowsPrefersLocalAppData Windows 上优先用 %LOCALAPPDATA%：
// 域账户的 %APPDATA% 是 Roaming，会把上百 MB 的集合同步到服务器。
func TestDataDirWindowsPrefersLocalAppData(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "")
	local := filepath.Join(t.TempDir(), "AppData", "Local")
	t.Setenv("LOCALAPPDATA", local)
	withGoos(t, "windows")

	got, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir: %v", err)
	}
	if want := filepath.Join(local, "api-doc-viva"); got != want {
		t.Fatalf("应优先 LOCALAPPDATA：got %q want %q", got, want)
	}
}

// TestDataDirHonoursXDGOnEveryPlatform XDG_DATA_HOME 在三个平台都优先：
// 既是 Flatpak 的沙箱重定向口子，也让单测不必写真实 home。
func TestDataDirHonoursXDGOnEveryPlatform(t *testing.T) {
	data := filepath.Join(t.TempDir(), "xdg-data")
	t.Setenv("XDG_DATA_HOME", data)
	for _, target := range []string{"linux", "windows", "darwin"} {
		withGoos(t, target)
		got, err := DataDir()
		if err != nil {
			t.Fatalf("%s: DataDir: %v", target, err)
		}
		if want := filepath.Join(data, "api-doc-viva"); got != want {
			t.Errorf("%s 下应尊重 XDG_DATA_HOME：got %q want %q", target, got, want)
		}
	}
}
