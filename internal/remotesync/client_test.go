package remotesync

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// fakeServer 模拟服务端的 {code,msg,data} 信封与几条同步接口。
func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, data string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"msg":"success","data":` + data + `}`))
	}
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			_, _ = w.Write([]byte(`{"code":401,"msg":"未登录","data":null}`))
			return
		}
		write(w, `{"server_version":"1.0.0","api_version":"1","sync_proto":1,"features":["sync"],"min_client_version":"0.1.0"}`)
	})
	mux.HandleFunc("/api/project", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page_size") == "" {
			t.Errorf("项目列表必须带分页参数，实际 %s", r.URL.RawQuery)
		}
		write(w, `{"items":[{"id":7,"title":"订单服务"}],"total":1}`)
	})
	mux.HandleFunc("/api/sync/state", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("project_id") != "7" {
			t.Errorf("project_id = %q", r.URL.Query().Get("project_id"))
		}
		write(w, `{"cursor":42,"oldest_available":10}`)
	})
	mux.HandleFunc("/api/sync/changes", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"cursor":50,"items":[{"type":"api","uid":"u1","op":"upsert","item_rev":50}],"has_more":false}`)
	})
	mux.HandleFunc("/api/sync/snapshot", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"cursor":50,"items":[{"type":"group","uid":"g1","op":"upsert","item_rev":48}],"has_more":true}`)
	})
	mux.HandleFunc("/api/sync/push", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"results":[{"op_id":"a","status":"ok","item_rev":51},{"op_id":"b","status":"conflict","item_rev":50}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestClientReadsEnvelope(t *testing.T) {
	srv := fakeServer(t)
	c := New(srv.URL+"/", "tok", "dev-1") // 尾部斜杠要被吃掉

	meta, err := c.Meta()
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.ServerVersion != "1.0.0" || meta.SyncProto != 1 {
		t.Fatalf("meta 字段不对：%+v", meta)
	}

	projects, err := c.Projects()
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	if len(projects) != 1 || projects[0].ID != 7 || projects[0].Title != "订单服务" {
		t.Fatalf("项目列表不对：%+v", projects)
	}

	state, err := c.State(7)
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if state.Cursor != 42 || state.OldestAvailable != 10 {
		t.Fatalf("state 不对：%+v", state)
	}

	changes, err := c.Changes(7, 40, 0) // limit 0 → 走默认 200
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if changes.Cursor != 50 || len(changes.Items) != 1 || changes.Items[0].UID != "u1" {
		t.Fatalf("changes 不对：%+v", changes)
	}

	snap, err := c.Snapshot(7, 0, 50)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if !snap.HasMore || len(snap.Items) != 1 {
		t.Fatalf("snapshot 不对：%+v", snap)
	}

	pushed, err := c.Push(&PushReq{ProjectID: 7, Ops: []Op{{OpID: "a", Op: "upsert", Type: "api", UID: "u1"}}})
	if err != nil {
		t.Fatalf("Push: %v", err)
	}
	if len(pushed.Results) != 2 || pushed.Results[1].Status != "conflict" {
		t.Fatalf("push 结果不对（逐条状态必须保留）：%+v", pushed)
	}
}

// 服务端非 200 的 code 要带上 msg，不能只报 HTTP 状态。
func TestClientSurfacesServerMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":401,"msg":"令牌无效","data":null}`))
	}))
	defer srv.Close()

	_, err := New(srv.URL, "bad", "").Meta()
	if err == nil || !strings.Contains(err.Error(), "令牌无效") {
		t.Fatalf("应带出服务端 msg，实际 %v", err)
	}
}

// 没配地址时直接报错，不要发一个空 URL 出去。
func TestClientRequiresBaseURL(t *testing.T) {
	if _, err := New("", "tok", "").Meta(); err == nil {
		t.Fatal("空地址应报错")
	}
}

// 响应不是 JSON（比如反代返回 HTML 错误页）时，错误信息里要带上片段方便排查。
func TestClientReportsNonJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>502 Bad Gateway</html>"))
	}))
	defer srv.Close()

	_, err := New(srv.URL, "tok", "").Meta()
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("应带出响应片段，实际 %v", err)
	}
}

// 真服务端联调：设置 SYNC_SERVER 与 SYNC_TOKEN 才跑（默认跳过，不进日常门禁）。
//
//	SYNC_SERVER=http://127.0.0.1:9090 SYNC_TOKEN=$(cat /tmp/adtoken.txt) \
//	  go test ./internal/remotesync/ -run TestClientAgainstDevServer -v
func TestClientAgainstDevServer(t *testing.T) {
	base, token := os.Getenv("SYNC_SERVER"), os.Getenv("SYNC_TOKEN")
	if base == "" || token == "" {
		t.Skip("未设置 SYNC_SERVER / SYNC_TOKEN，跳过真服务端联调")
	}
	c := New(base, token, "viva-dev")

	meta, err := c.Meta()
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.SyncProto != 1 {
		t.Fatalf("协议号 %d，客户端按 1 实现", meta.SyncProto)
	}
	t.Logf("服务端 %s，协议 v%d，特性 %v", meta.ServerVersion, meta.SyncProto, meta.Features)

	projects, err := c.Projects()
	if err != nil {
		t.Fatalf("Projects: %v", err)
	}
	t.Logf("项目 %d 个", len(projects))

	// 没有项目时只验到能力协商与列表读取；有项目就连同步状态。
	if len(projects) == 0 {
		t.Log("服务端还没有项目，跳过 state/changes")
		return
	}
	state, err := c.State(projects[0].ID)
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if projects[0].Title == "" {
		t.Fatal("项目名是空的：服务端字段是 title，Project 必须解析它")
	}
	t.Logf("项目 %q 游标 %d（最老可用 %d）", projects[0].Title, state.Cursor, state.OldestAvailable)
	if _, err := c.Changes(projects[0].ID, 0, 10); err != nil {
		t.Fatalf("Changes: %v", err)
	}
}

// 文档图片：只认同源且路径在 /uploads/ 或 /api/file/ 下，外链一律拒绝。
func TestSameOriginAssetURL(t *testing.T) {
	c := New("http://127.0.0.1:9090", "tok", "")
	ok := []string{
		"/uploads/ab12.png",
		"http://127.0.0.1:9090/api/file/ab12",
		"/api/file/cd34",
	}
	for _, raw := range ok {
		if _, err := c.sameOriginAssetURL(raw); err != nil {
			t.Fatalf("%q 应被接受：%v", raw, err)
		}
	}
	bad := []string{
		"https://evil.example.com/uploads/a.png", // 跨域
		"/api/other/a.png",                       // 路径不合法
		"relative.png",                           // 不是站内绝对路径
	}
	for _, raw := range bad {
		if _, err := c.sameOriginAssetURL(raw); err == nil {
			t.Fatalf("%q 应被拒绝", raw)
		}
	}
}

// 上传走 multipart，服务端返回的 url/hash 要原样带出。
func TestUploadAssetReadsURLAndHash(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/file/upload" {
			t.Errorf("意外的请求 %s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "multipart/form-data") {
			t.Errorf("应走 multipart，实际 %q", ct)
		}
		_, _ = w.Write([]byte(`{"code":200,"msg":"success","data":{"url":"/uploads/ab12.png","hash":"ab12"}}`))
	}))
	defer srv.Close()

	u, h, err := New(srv.URL, "tok", "").UploadAsset([]byte("png-bytes"), "a.png")
	if err != nil {
		t.Fatalf("UploadAsset: %v", err)
	}
	if u != "/uploads/ab12.png" || h != "ab12" {
		t.Fatalf("返回值不对：%q %q", u, h)
	}
}
