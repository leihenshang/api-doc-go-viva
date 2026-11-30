package syncengine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/leihenshang/api-doc-go-viva/internal/explorer"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSyncServer 模拟同步服务端：能力协商 + 快照 + 推送。
func fakeSyncServer(t *testing.T, snapshotBody string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, data string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"msg":"success","data":` + data + `}`))
	}
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"server_version":"1.0.0","api_version":"1","sync_proto":1,"features":["sync"],"min_client_version":"0.1.0"}`)
	})
	mux.HandleFunc("/api/sync/state", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"cursor":5,"oldest_available":0}`)
	})
	mux.HandleFunc("/api/sync/snapshot", func(w http.ResponseWriter, r *http.Request) {
		write(w, snapshotBody)
	})
	mux.HandleFunc("/api/sync/changes", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"cursor":5,"items":[],"has_more":false}`)
	})
	mux.HandleFunc("/api/sync/push", func(w http.ResponseWriter, r *http.Request) {
		var req PushReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("解析 push 请求: %v", err)
		}
		var results []string
		for _, op := range req.Ops {
			// 一律接受：验证的是客户端侧「推上去之后状态清干净」。
			results = append(results, `{"op_id":"`+op.OpID+`","status":"ok","item_rev":9}`)
		}
		write(w, `{"results":[`+strings.Join(results, ",")+`],"cursor":9}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// 一次完整的 pull：服务端的分组 + 请求要落到本地文件，且写回 uid 与 baseRev。
func TestEnginePullCreatesLocalFiles(t *testing.T) {
	snapshot := `{"cursor":5,"items":[
		{"type":"group","uid":"uid-orders","op":"upsert","item_rev":3,"payload":{"title":"订单"}},
		{"type":"api","uid":"uid-create","op":"upsert","item_rev":5,
		 "payload":{"name":"下单","method":"POST","url":"http://example.invalid/order","group_uid":"uid-orders","extra":"{\"desc\":\"创建一个订单\"}"}}
	],"has_more":false}`
	srv := fakeSyncServer(t, snapshot)

	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	bind := BindInfo{Linked: true, ServerURL: srv.URL, ProjectID: 1, Mode: ModeAuto}
	engine, err := NewEngine(coll, bind, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Pulled != 2 {
		t.Fatalf("应拉取 2 条，实际 %d（errors=%v）", rep.Pulled, rep.Errors)
	}

	// 分组落地成目录
	folderPath := filepath.Join(dir, "订单")
	if info, err := os.Stat(folderPath); err != nil || !info.IsDir() {
		t.Fatalf("分组目录没建出来：%v", err)
	}
	// 请求落地成文件，且带 uid / baseRev / 说明
	filePath := filepath.Join(folderPath, "下单.yml")
	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("请求文件没建出来：%v", err)
	}
	for _, want := range []string{"uid-create", "base_rev: 5", "创建一个订单", "POST"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("文件里缺 %q：\n%s", want, raw)
		}
	}
	// 游标要记住
	if got, _ := LoadBind(dir); got.Cursor != 5 {
		t.Fatalf("游标应为 5，实际 %d", got.Cursor)
	}
}

// pull 之后本地改文件再跑一轮：脏条目要推上去，推完不再脏。
func TestEnginePushDirtyRequests(t *testing.T) {
	srv := fakeSyncServer(t, `{"cursor":5,"items":[],"has_more":false}`)
	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	bind := BindInfo{Linked: true, ServerURL: srv.URL, ProjectID: 1, Cursor: 5, Mode: ModeAuto}
	engine, err := NewEngine(coll, bind, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// 先确认有脏条目（造的两个都没同步过）
	dirty, _ := coll.DirtyNodes()
	if len(dirty) == 0 {
		t.Fatal("初始应有脏条目")
	}

	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Pushed == 0 {
		t.Fatalf("应有推送，实际 0（errors=%v）", rep.Errors)
	}
	// 推完不该再有脏条目
	dirty, _ = coll.DirtyNodes()
	if len(dirty) != 0 {
		t.Fatalf("推送后不该再脏：%+v", dirty)
	}
}

// 版本落后时服务端回 conflict：要计冲突，并且不把条目误标成已同步。
func TestEngineConflictKeepsDirty(t *testing.T) {
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter, data string) {
		_, _ = w.Write([]byte(`{"code":200,"msg":"success","data":` + data + `}`))
	}
	mux.HandleFunc("/api/meta", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"server_version":"1","api_version":"1","sync_proto":1,"features":[],"min_client_version":"0"}`)
	})
	mux.HandleFunc("/api/sync/state", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"cursor":5,"oldest_available":0}`)
	})
	mux.HandleFunc("/api/sync/changes", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"cursor":5,"items":[],"has_more":false}`)
	})
	mux.HandleFunc("/api/sync/push", func(w http.ResponseWriter, r *http.Request) {
		var req PushReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		var results []string
		for _, op := range req.Ops {
			results = append(results, `{"op_id":"`+op.OpID+`","status":"conflict","item_rev":99}`)
		}
		write(w, `{"results":[`+strings.Join(results, ",")+`],"cursor":99}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, _ := OpenCollection(dir)
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{Linked: true, ServerURL: srv.URL, ProjectID: 1, Cursor: 5}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Conflicts == 0 {
		t.Fatalf("应记冲突，实际 0（pushed=%d）", rep.Pushed)
	}
	// 冲突条目不能算已同步：内容还没上去
	dirty, _ := coll.DirtyNodes()
	var anyConflictDirty bool
	for _, node := range dirty {
		if node.UID != "" {
			anyConflictDirty = true
		}
	}
	if !anyConflictDirty {
		t.Fatal("冲突后条目应保持脏，下轮重推")
	}
}

// 未绑定或没令牌时直接报错，不发请求。
func TestNewEngineRejectsUnbound(t *testing.T) {
	dir := writeSyncCollection(t)
	coll, _ := OpenCollection(dir)
	defer func() { _ = coll.Close() }()

	if _, err := NewEngine(coll, BindInfo{}, "tok"); err == nil {
		t.Fatal("未绑定应报错")
	}
	if _, err := NewEngine(coll, BindInfo{Linked: true, ServerURL: "http://x", ProjectID: 1}, ""); err == nil {
		t.Fatal("没令牌应报错")
	}
}

// 协议版本不匹配要明确拒绝，不能带着过期协议跑。
func TestEngineRejectsProtocolMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"msg":"ok","data":{"server_version":"9","api_version":"1","sync_proto":99,"features":[],"min_client_version":"0"}}`))
	}))
	defer srv.Close()

	dir := writeSyncCollection(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, _ := OpenCollection(dir)
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{Linked: true, ServerURL: srv.URL, ProjectID: 1}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	if _, err := engine.RunOne(); err == nil || !strings.Contains(err.Error(), "协议") {
		t.Fatalf("协议不匹配应报错，实际 %v", err)
	}
}

// 三档模式的行为差异：mirror 只拉不推，auto/manual 都推。
func TestEngineModeMirrorDoesNotPush(t *testing.T) {
	srv := fakeSyncServer(t, `{"cursor":5,"items":[],"has_more":false}`)
	dir := writeSyncCollectionUID(t, "uid-m-"+NewUID()[:8], "uid-r-"+NewUID()[:8])
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{
		Linked: true, ServerURL: srv.URL, ProjectID: 1, Cursor: 5, Mode: ModeMirror,
	}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Pushed != 0 {
		t.Fatalf("镜像模式不该推送，实际 %d", rep.Pushed)
	}
	// 本地改动原地保留：条目仍然脏
	dirty, _ := coll.DirtyNodes()
	if len(dirty) == 0 {
		t.Fatal("镜像模式不该把条目标成已同步")
	}
}

// auto / manual 都会推（区别在「谁触发」，不在引擎）。
func TestEngineModeAutoPushes(t *testing.T) {
	srv := fakeSyncServer(t, `{"cursor":5,"items":[],"has_more":false}`)
	dir := writeSyncCollectionUID(t, "uid-a-"+NewUID()[:8], "uid-b-"+NewUID()[:8])
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{
		Linked: true, ServerURL: srv.URL, ProjectID: 1, Cursor: 5, Mode: ModeAuto,
	}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Pushed == 0 {
		t.Fatalf("auto 模式应推送，实际 0（errors=%v）", rep.Errors)
	}
}

// 文档 / 示例 / 环境变量：三类都要能从服务端落地到本地。
func TestEnginePullDocsExamplesAndEnvs(t *testing.T) {
	snapshot := `{"cursor":7,"items":[
		{"type":"doc","uid":"uid-doc","op":"upsert","item_rev":6,
		 "payload":{"name":"接入说明","content":"# 标题\n正文","doc_seq":2}},
		{"type":"variable_env","uid":"uid-env","op":"upsert","item_rev":6,
		 "payload":{"name":"dev"}},
		{"type":"variable","uid":"uid-var","op":"upsert","item_rev":7,
		 "payload":{"name":"dev","value":"http://dev.local","enabled":true}}
	],"has_more":false}`
	srv := fakeSyncServer(t, snapshot)

	dir := writeSyncCollectionUID(t, "uid-g-"+NewUID()[:8], "uid-r-"+NewUID()[:8])
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{
		Linked: true, ServerURL: srv.URL, ProjectID: 1, Mode: ModeMirror,
	}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	// mirror 只拉不推：正好用来只验拉取，不掺推送。
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Skipped != 0 {
		t.Fatalf("这三类现在都能落盘，不该有跳过：skipped=%d errors=%v", rep.Skipped, rep.Errors)
	}

	// 文档：内容落到 .md
	docs, err := coll.ListDocs()
	if err != nil {
		t.Fatalf("ListDocs: %v", err)
	}
	var docFound bool
	for _, doc := range docs {
		// 文档的 uid 由 explorer 按 frontmatter/路径生成，这里只验「内容落地了」。
		if strings.Contains(doc.Content, "标题") {
			docFound = true
		}
	}
	if !docFound {
		t.Fatalf("文档没落地：%+v", docs)
	}

	// 环境 + 变量：dev 里应有 host 变量
	envs, err := coll.ListEnvs()
	if err != nil {
		t.Fatalf("ListEnvs: %v", err)
	}
	var varFound bool
	for _, env := range envs {
		if env.Name != "dev" {
			continue
		}
		for _, v := range env.Vars {
			if v.Value == "http://dev.local" && v.Enabled {
				varFound = true
			}
		}
	}
	if !varFound {
		t.Fatalf("环境变量没落地：%+v", envs)
	}
}

// 环境 / 变量 / 示例都能推出去：索引已扩到这三类节点。
func TestEnginePushEnvsAndExamples(t *testing.T) {
	srv := fakeSyncServer(t, `{"cursor":5,"items":[],"has_more":false}`)
	dir := writeSyncCollectionUID(t, "uid-g-"+NewUID()[:8], "uid-r-"+NewUID()[:8])

	// 造一个带 uid 的环境（环境 + 一个变量）
	if err := os.MkdirAll(filepath.Join(dir, "environments"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	envBody := "info:\n  name: dev\nuid: uid-env\nvars:\n" +
		"  - uid: uid-var\n    name: host\n    value: http://dev.local\n    enabled: true\n    secret: false\n"
	if err := os.WriteFile(filepath.Join(dir, "environments", "dev.yml"), []byte(envBody), 0o644); err != nil {
		t.Fatalf("写环境: %v", err)
	}
	// 造一个示例（挂在 users/login.yml 上）
	if _, err := explorer.SaveExample(dir, "users/login.yml", explorer.Example{
		Name: "成功", Status: 200, Body: `{"ok":true}`, Seq: 1,
	}); err != nil {
		t.Fatalf("写示例: %v", err)
	}

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	// 三类节点都应进索引
	kinds := map[string]int{}
	all, _ := coll.db.List()
	for _, node := range all {
		kinds[node.Type]++
	}
	for _, want := range []string{"variable_env", "variable", "example"} {
		if kinds[want] == 0 {
			t.Fatalf("索引里没有 %s 节点：%v", want, kinds)
		}
	}

	engine, err := NewEngine(coll, BindInfo{
		Linked: true, ServerURL: srv.URL, ProjectID: 1, Cursor: 5, Mode: ModeAuto,
	}, "tok")
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	if rep.Skipped != 0 {
		t.Fatalf("三类都该能推，不该有跳过：skipped=%d errors=%v", rep.Skipped, rep.Errors)
	}
	// 分组 + 请求 + 环境 + 变量 + 示例 = 5
	if rep.Pushed < 5 {
		t.Fatalf("应至少推 5 条（分组/请求/环境/变量/示例），实际 %d（errors=%v）", rep.Pushed, rep.Errors)
	}
}
