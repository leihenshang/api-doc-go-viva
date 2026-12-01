# AGENTS.md

给 AI 编码助手的项目约定。**改界面前先读** [`.claude/skills/building-with-viva/SKILL.md`](.claude/skills/building-with-viva/SKILL.md)
（Viva 官方约定，`.agents/skills/` 是只读副本），再回来看本文件。

## 项目是什么

`api-doc-go-viva` 是 api-doc-go 桌面客户端的 **Viva 原生 GPU 绘制验证版**：复用
`api-doc-go-share/collection` 的集合文件与发送逻辑，界面用 `github.com/vivaui/viva@v0.6.9` 重写。

| 目录 | 内容 |
|---|---|
| `main.go` | 入口（`-collection A,B` 多根、`-env` 选环境） |
| `internal/view/` | 界面：`model` 状态 / `tree` 集合树 / `page` 布局 / `panes` 分段 / `dialogs` 弹窗 |
| `internal/explorer/` | 集合读写 | 
| `internal/send/` | 请求发送 |
| `ui_reference/` | 界面基线 |
| `doc/` | 文档库，按 `规范/ 设计/ 测试记录/ 踩坑/ 升级记录/ 问题记录/` 分类；分类索引与「新文档该放哪一类」见 [`doc/README.md`](doc/README.md) |

无集合启动是**正常路径**：`view.New(nil, …)` 造占位集合走 `welcomePage`。别当错误退出，否则
Windows 双击 exe 只会闪退。

## 命令

```bash
export PATH=$PATH:$HOME/go/bin
GOWORK=off go build ./...        # 父目录 go.work 不含本模块，必须关掉
GOWORK=off go test -race ./...
bash scripts/check.sh            # 门禁：gofmt → build → vet → test（含 UI 规范检查）

bin/dev start|status|log|stop    # 后台起窗口，日志 bin/.cache/dev.log
COLLECTION=../api-doc-go-flutter/sample-collection ENV_NAME=dev bin/dev start
```

## 用 Viva 时

1. **先读 skill**，再写界面。它规定：绘制路径禁反射与属性包、空闲不画、声明期不分配、
   命中标识交给 `gfx.Tree`、后台工作走 `ui.Effect`、未测量不许宣称「零分配」。
2. **先 `go doc` 再猜 API**。`go doc github.com/vivaui/viva/ui` 是权威清单；里面没有的符号就是不存在，
   不要发明再包一层绕过去。示例在模块的 `examples/guides`、`internal/componentdemo`。
3. **优先无头验证**：`gofmt` → `go vet` → `app.Driver` 用例（`Click`/`Move`/`Type`/`Snapshot`）→
   无头 `layout` → 最后才开真窗口看观感。装了 `viva` 命令可加 `viva vet`（本机未装）。
4. **如实说明验到哪一步**。单测 / 无头布局 / 真窗口 / 输入法是四种结论，不要混着说。

skill 是上游原样拷贝（0444，别就地改）。升级 Viva 后按版本覆盖并随代码提交：

```bash
V=$(go list -m -f '{{.Version}}' github.com/vivaui/viva)
SRC="$(go env GOMODCACHE)/github.com/vivaui/viva@$V/docs/skills/building-with-viva"
for d in .claude .agents; do install -m 444 "$SRC/SKILL.md" "$SRC/recipes.md" "$d/skills/building-with-viva/"; done
```

## UI 规范（改界面前必读）

细则、正反例与参考实现坐标见 [`doc/规范/UI规范.md`](doc/规范/UI规范.md)。三条底线是**缺陷判定，不是偏好**：

1. **纵向溢出** — 内容可能长就必须能滚：`ui.Scroll(c).Grow(1).FillWidth().Scrollbars()`
   + 内层 `ui.Column(...).PadRight(px(scrollbarGutter))`（覆盖式滚动条要留白，见下）。
   **Modal 里定高用 `Grow(1)`/`Fill()`，不要手写 `Height(px(N))`** —— 算小了滚动区会盖住 footer。
2. **横向溢出** — 路径 / URL / 文件名 / 错误信息这类用户数据，必须 `.Ellipsis()` + `Tooltip`
   （非树结构）或 `LabelFor`（树里的行）；同行的文字要 `MinWidth(0)` 才收缩得动。
   只截断不给看全文，比溢出更恼人。
3. **Modal 三段结构** — 内容只放 body 且自己套滚动区；按钮只放 footer（`ui.Modal` 第六参，必填），
   塞进内容 Column 会跟着滚走。

**强制方式**：`scripts/check.sh` 里的 `TestUIRules`（`internal/view/uilint_test.go`）用 AST 扫这三条。
存量违规登记在 `internal/view/uilint_baseline.txt`（只提示），**基线之外新增直接失败**；
修掉一处就删一行。确属固定几行的弹窗，函数上一行写 `// uilint:allow 原因`。

## 硬规则（违反会 panic 或返工）

| 规则 | 后果与做法 |
|---|---|
| **树键必须带集合根**：`dirKey(rootDir, dir)` / `entryKey(rootDir, file)` / `"root:"+col.Dir` | 手写 `"dir:"+dir` 在两个根有同名相对路径时会 `panic: two siblings have the key`。回归用例 `TestTwoRootsWithSamePathsShareNoTreeKeys`，详见 [`doc/踩坑/环境与崩溃.md`](doc/踩坑/环境与崩溃.md) |
| **滚动区内容容器必须 `PadRight(px(scrollbarGutter))`** | 否则覆盖式滚动条压住右端文字与按钮。留白是固定值，显隐时不跳。回归用例 `TestMCPContentKeepsClearOfScrollbar` |
| **菜单状态必须单一入口写**：`m.openTreeMenu(...)` | 集合/条目/分组三种 `ui.Menu` 共用一个 `menuOpen`，各自只清自己那一对必然叠加。n 个菜单共享一个标志时，用统一入口同时写全部归属标记 |
| **GUI 验证必须用软件 Vulkan** | `VK_ICD_FILENAMES=/usr/share/vulkan/icd.d/lvp_icd.x86_64.json bin/dev start`。硬件 Vulkan 会与 IDE 的 Electron GPU 抢卡，把 IDE 带崩（SIGTRAP） |
| **xdotool 坐标是物理像素**（本机 ×1.25） | 每次重启重新取窗口 ID 与位置；`mousedown` 与 `mouseup` 必须写在同一条命令里 |

## 集合树改动清单（易错点）

- 键只用 `dirKey` / `entryKey` / `"root:"+dir`，保证一次绘制内唯一；`m.expanded` 的键与行键一致，跨集合不共用。
- 选中：`selectEntryRow` / `selectFolderDir` 写 `m.selKey` 与 `m.pendingKey`，`applySelect` /
  `applyPendingSelect` 下一帧才生效（Tree 行数要等画完一帧）。
- 拖放：`canDrop` 只判定，`dropRow` 才落盘；跨集合移动要重扫两个根，源根标签由 `refreshTabs` 关闭。
- 移动 / 克隆 / 删除分组后，前缀变化要同步 `tabs[].file`、`m.req.file`、`m.entryFile`、`m.selKey`、
  `m.pendingSelect`（参考 `moveFolder` / `moveEntry` 的 remap）。
- 分组移动到同名目标的直属目录时**报错**，不要偷偷改名。

## 提交前

```bash
gofmt -l internal && bash scripts/check.sh && GOWORK=off go test -race ./...
```

- 新增交互必须有 `internal/view/view_test.go` 那类无头驱动用例（点 / 悬停 → 断言模型与画面文字）。
- 涉及磁盘格式（seq / uid / 回收站 / 克隆）的，同时在 `internal/explorer/*_test.go` 断言文件内容。
- 不引入每帧分配：派生数据在状态变化时算一次。
