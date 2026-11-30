package syncengine

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeAssetServer 提供 /uploads/<hash> 的图片与 /api/file/upload 的上传。
func fakeAssetServer(t *testing.T, png []byte, hash string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/uploads/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("/api/file/upload", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"msg":"ok","data":{"url":"/uploads/` + hash + `","hash":"` + hash + `"}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

var pngBytes = []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 32))

// 拉取：服务端的 /uploads/<hash> 要下载到 assets/，正文改成本地 /doc-assets/<hash>。
func TestLocalizeContentDownloadsServerImages(t *testing.T) {
	remoteHash := ContentHash(pngBytes)
	srv := fakeAssetServer(t, pngBytes, remoteHash)

	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{Linked: true, ServerURL: srv.URL, ProjectID: 1, Mode: ModeMirror}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	content := "图一：![架构](" + srv.URL + "/uploads/" + remoteHash + ")\n外链：![](https://cdn.example.com/a.png)"
	rep := &Report{}
	got := engine.localizeContent(content, rep)

	if !strings.Contains(got, DocAssetURLPrefix+remoteHash) {
		t.Fatalf("服务端图片没换成本地地址：%s", got)
	}
	if !strings.Contains(got, "https://cdn.example.com/a.png") {
		t.Fatalf("外链不该被改写：%s", got)
	}
	if !coll.HasAsset(remoteHash) {
		t.Fatal("图片没落到 assets/")
	}
	if rep.Assets != 1 {
		t.Fatalf("应记 1 张新图片，实际 %d", rep.Assets)
	}
	// 已记住 hash → 服务端 URL，推送时能直接写回
	if engine.Bind.AssetURLs[remoteHash] == "" {
		t.Fatal("没记住 hash 对应的服务端地址")
	}
}

// 推送：本地 /doc-assets/<hash> 要上传后换成服务端地址。
func TestServerizeContentUploadsLocalImages(t *testing.T) {
	localHash := ContentHash(pngBytes)
	srv := fakeAssetServer(t, pngBytes, localHash)

	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	// 先把图片放进本地 assets/
	if _, err := coll.SaveAsset(localHash, pngBytes); err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}

	engine, err := NewEngine(coll, BindInfo{Linked: true, ServerURL: srv.URL, ProjectID: 1, Mode: ModeAuto}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep := &Report{}
	got := engine.serverizeContent("![a]("+DocAssetURL(localHash)+")", rep)

	if !strings.Contains(got, "/uploads/"+localHash) {
		t.Fatalf("本地地址没换成服务端地址：%s", got)
	}
	if rep.Assets != 1 {
		t.Fatalf("应记 1 张上传，实际 %d", rep.Assets)
	}
}

// 不合法的 hash（文档里当示例写的文字）原样保留，不能把正文改坏。
func TestServerizeContentLeavesInvalidHashAlone(t *testing.T) {
	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, _ := OpenCollection(dir)
	defer func() { _ = coll.Close() }()

	engine, _ := NewEngine(coll, BindInfo{Linked: true, ServerURL: "http://127.0.0.1:1", ProjectID: 1}, "tok")
	content := "说明：本地图片形如 " + DocAssetURLPrefix + "abc123"
	if got := engine.serverizeContent(content, &Report{}); got != content {
		t.Fatalf("非法 hash 不该被改写：%q", got)
	}
}
