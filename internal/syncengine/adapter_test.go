package syncengine

import (
	"testing"

	collection "github.com/leihenshang/api-doc-go-share/collection"
)

// 环境在两边表示不同（名字在 share 里是 info.name），转换必须双向无损。
func TestEnvRoundTrip(t *testing.T) {
	file := &collection.EnvFile{UID: "u1", Vars: []Var{{UID: "v1", Name: "host", Value: "a"}}}
	file.Info.Name = "dev"

	env := EnvFromFile(file)
	if env.UID != "u1" || env.Name != "dev" || len(env.Vars) != 1 {
		t.Fatalf("转出错了：%+v", env)
	}

	back := EnvToFile(env, map[string]any{"unknown": 1})
	if back.UID != "u1" || back.Info.Name != "dev" || len(back.Vars) != 1 {
		t.Fatalf("转回错了：%+v", back)
	}
	if back.Extra["unknown"] != 1 {
		t.Fatalf("未知顶层字段必须原样带回：%+v", back.Extra)
	}

	if got := EnvFromFile(nil); got.Name != "" || got.Vars != nil {
		t.Fatalf("nil 应转成零值：%+v", got)
	}
}

// 只放行位图：SVG 能在同源页面执行脚本，必须拒。
func TestSniffImageMime(t *testing.T) {
	ok := map[string][]byte{
		"image/png":  []byte("\x89PNG\r\n\x1a\n0000"),
		"image/jpeg": {0xFF, 0xD8, 0xFF, 0xE0, 0x00},
		"image/gif":  []byte("GIF89a......"),
		"image/webp": []byte("RIFF....WEBPVP8 "),
	}
	for want, data := range ok {
		if got := SniffImageMime(data); got != want {
			t.Fatalf("%v → %q，期望 %q", data, got, want)
		}
	}
	if got := SniffImageMime([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); got != "" {
		t.Fatalf("SVG 不该被当图片放行：%q", got)
	}
	if got := SniffImageMime(nil); got != "" {
		t.Fatalf("空数据该返回空串：%q", got)
	}
}

// 内容寻址文件名只认 64 位小写 hex —— 同时挡路径穿越。
func TestValidAssetHash(t *testing.T) {
	good := ContentHash([]byte("png"))
	if !ValidAssetHash(good) {
		t.Fatalf("%q 应合法", good)
	}
	for _, bad := range []string{
		"", "abc", "../etc/passwd",
		"ABCDEF" + good[6:], // 大写
		good + "0",          // 太长
		good[:63],           // 太短
	} {
		if ValidAssetHash(bad) {
			t.Fatalf("%q 应被拒", bad)
		}
	}
}

func TestDocAssetURL(t *testing.T) {
	if got := DocAssetURL("ab12"); got != "/doc-assets/ab12" {
		t.Fatalf("URL 前缀不对：%q", got)
	}
}

// 示例目录与请求同目录同名：users/login.yml → users/login.examples
func TestExampleDirForPath(t *testing.T) {
	cases := map[string]string{
		"users/login.yml":    "users/login.examples",
		"login.yml":          "login.examples",
		`users\login.yml`:    `users\login.examples`,
		"a/b/c/get-user.yml": "a/b/c/get-user.examples",
		"":                   "",
	}
	for in, want := range cases {
		if got := ExampleDirForPath(in); got != want {
			t.Fatalf("%q → %q，期望 %q", in, got, want)
		}
	}
}

// 字段映射的 hash 必须与 map 遍历顺序无关，否则每轮同步都会误判 dirty。
func TestFieldMappingHashIsOrderIndependent(t *testing.T) {
	a := FieldMapping{UID: "f1", Mappings: map[string]string{"x": "1", "y": "2", "z": "3"}}
	b := FieldMapping{UID: "f1", Mappings: map[string]string{"z": "3", "x": "1", "y": "2"}}
	if FieldMappingHash(a) != FieldMappingHash(b) {
		t.Fatal("同一份映射算出不同 hash：排序没生效")
	}
	c := FieldMapping{UID: "f1", Mappings: map[string]string{"x": "1", "y": "2", "z": "4"}}
	if FieldMappingHash(a) == FieldMappingHash(c) {
		t.Fatal("内容不同却算出同一个 hash")
	}
}
