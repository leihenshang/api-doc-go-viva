package syncengine

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// 真服务端联调（默认跳过）：
//
//	SYNC_SERVER=http://127.0.0.1:9090 SYNC_TOKEN=$(cat /tmp/adtoken.txt) SYNC_PROJECT=1 \
//	  go test ./internal/syncengine/ -run TestEngineAgainstDevServer -v
//
// 验证的是**闭环**：本地推上去 → 服务端查得到 → 再跑一轮不重复推。
func TestEngineAgainstDevServer(t *testing.T) {
	base, token := os.Getenv("SYNC_SERVER"), os.Getenv("SYNC_TOKEN")
	if base == "" || token == "" {
		t.Skip("未设置 SYNC_SERVER / SYNC_TOKEN，跳过真服务端联调")
	}
	projectID := uint64(1)
	if raw := os.Getenv("SYNC_PROJECT"); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			projectID = parsed
		}
	}

	// 每次跑都用新 uid：真服务端上同名 uid 会拿 base_rev=0 去撞已有版本，必然 conflict。
	suffix := NewUID()[:8]
	folderUID, requestUID := "uid-users-"+suffix, "uid-login-"+suffix
	dir := writeSyncCollectionUID(t, folderUID, requestUID)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	bind := BindInfo{Linked: true, ServerURL: base, ProjectID: projectID, Mode: ModeAuto}
	engine, err := NewEngine(coll, bind, token)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// 第一轮：本地两条脏（分组 + 请求），应全部推上去。
	first, err := engine.RunOne()
	if err != nil {
		t.Fatalf("第一轮 RunOne: %v", err)
	}
	t.Logf("第一轮：pulled=%d pushed=%d conflicts=%d rejected=%d skipped=%d errors=%v",
		first.Pulled, first.Pushed, first.Conflicts, first.Rejected, first.Skipped, first.Errors)
	if first.Pushed < 2 {
		t.Fatalf("应至少推上 2 条，实际 %d（errors=%v）", first.Pushed, first.Errors)
	}
	if first.Rejected > 0 {
		t.Fatalf("不该有被拒的条目：%v", first.Errors)
	}

	// 服务端确实收到了：从 0 游标拉一遍，能找到我们的 uid。
	changes, err := engine.CLI.Changes(projectID, 0, 200)
	if err != nil {
		t.Fatalf("回查服务端: %v", err)
	}
	found := map[string]bool{}
	for _, item := range changes.Items {
		found[item.UID] = true
	}
	for _, uid := range []string{folderUID, requestUID} {
		if !found[uid] {
			t.Fatalf("服务端没有 %s（items=%d）", uid, len(changes.Items))
		}
	}
	t.Logf("服务端回查到 %d 条变更", len(changes.Items))

	// 第二轮：已经同步过，不该再推。
	second, err := engine.RunOne()
	if err != nil {
		t.Fatalf("第二轮 RunOne: %v", err)
	}
	if second.Pushed != 0 {
		t.Fatalf("第二轮不该再推，实际 %d（errors=%v）", second.Pushed, second.Errors)
	}
	t.Logf("第二轮：pushed=%d（幂等）", second.Pushed)
}

// 反方向：空集合绑到同一个项目，应该把服务端的条目全拉下来（模拟第二台机器接入）。
func TestEngineAgainstDevServerPull(t *testing.T) {
	base, token := os.Getenv("SYNC_SERVER"), os.Getenv("SYNC_TOKEN")
	if base == "" || token == "" {
		t.Skip("未设置 SYNC_SERVER / SYNC_TOKEN，跳过真服务端联调")
	}
	projectID := uint64(1)
	if raw := os.Getenv("SYNC_PROJECT"); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			projectID = parsed
		}
	}

	// 只放清单的空集合：模拟「新机器第一次接入这个项目」。
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/opencollection.yml",
		[]byte("opencollection: 1.0.0\ninfo:\n  name: 空集合\n"), 0o644); err != nil {
		t.Fatalf("写清单: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	coll, err := OpenCollection(dir)
	if err != nil {
		t.Fatalf("OpenCollection: %v", err)
	}
	defer func() { _ = coll.Close() }()

	engine, err := NewEngine(coll, BindInfo{Linked: true, ServerURL: base, ProjectID: projectID, Mode: ModeAuto}, token)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	rep, err := engine.RunOne()
	if err != nil {
		t.Fatalf("RunOne: %v", err)
	}
	t.Logf("拉取：pulled=%d skipped=%d errors=%v", rep.Pulled, rep.Skipped, rep.Errors)
	if rep.Pulled == 0 {
		t.Fatalf("空集合应把服务端条目拉下来，实际 0（errors=%v）", rep.Errors)
	}

	// 本地应该真的多出文件（分组目录 + 请求文件）。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录: %v", err)
	}
	var dirs, files int
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != ".sync" {
			dirs++
		} else if !strings.HasSuffix(entry.Name(), ".yml") && !strings.HasPrefix(entry.Name(), ".") {
			files++
		}
	}
	if dirs == 0 && files == 0 {
		t.Fatalf("拉取后本地没有新增内容：%v", entries)
	}
	t.Logf("本地多出 %d 个目录、%d 个文件", dirs, files)
}
