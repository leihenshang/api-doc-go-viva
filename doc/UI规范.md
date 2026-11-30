# UI 规范（可判定细则）

> **agent 入口**：[`AGENTS.md`](../AGENTS.md) 的「UI 规范」一节有摘要与指针；本文是可判定细则。
> **强制手段**：`bash scripts/check.sh` 会跑 `internal/view/uilint_test.go`，违反规则直接失败 ——
> 光读文档不算遵循，跑过门禁才算。

本文只写「能一眼判对错」的规则。给不出判断标准的偏好（配色、间距微调）不写进来。

---

## 0. 三条硬底线

| # | 底线 | 违反后果 |
|---|---|---|
| 1 | 内容可能很长时，必须能滚动或分页 | 撑破容器、压住按钮、超出窗口 |
| 2 | 横向内容可能很长时，必须省略号 + 悬停看全文 | 挤歪同行的其它列、把右端控件顶出可视区 |
| 3 | Modal 内容区与底部按钮区必须分离 | 按钮被内容盖住，用户点不到「确定/取消」 |

这三条**不是偏好**，是缺陷。下面逐条给判定方法与正反例。

---

## 1. 纵向溢出：滚动或分页

### 1.1 判定

出现以下任一情况，就必须套滚动区：

- 渲染的是一个**条数不可控**的集合：`for ... range` 遍历集合条目、路由、历史、搜索结果、日志
- 内容高度依赖用户数据：多行说明、字段表的行数、响应体、文档正文
- 容器高度是固定的（Modal、面板、卡片）

**例外**（可以不加）：条数有硬上限且上限很小（≤ 5 行），例如固定的三段提示文字、定死 3 个输入框的表单。

### 1.2 标准写法

```go
// 弹窗/面板里：滚动区直接作为内容容器，不要再套写死高度的 Column
ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
    ui.Column(c).FillWidth().PadRight(px(scrollbarGutter)).Gap(px(8)).Children(func() {
        // 标题、说明、列表、表格全在这里
    })
})
```

三个要点，缺一个都会出问题：

1. **`Grow(1)` 而不是 `.Height(px(N))`** —— 手算高度一定会在某个字号或缩放下失真
2. **`PadRight(px(scrollbarGutter))`** —— viva 的滚动条是覆盖式的，不留白就压住右端按钮
3. **固定行（搜索框、工具栏）留在滚动区外** —— 滚动时它们不该跟着走

### 1.3 反例（真实事故）

`mockDialog` 第一版：

```go
ui.Column(c).FillWidth().Height(px(460)).Children(func() {   // ← 460 是手算的
    ui.Scroll(c).Grow(1)...Children(func() { ... })          // ← 滚动区在估算高度里
})
```

460 按「Modal 560 − 标题 − footer」估的，实际可用高度更小 → 滚动区算到 footer 底下 →
**最后几行路由压在「关闭/应用」按钮上，滚动条画到弹窗右边界外**。

改成 `Scroll` 直接放 body（见 1.2）后恢复正常。教训：**Modal 里定高用 `Grow`/`Fill`，不手算像素。**

### 1.4 条数真的上千时

先接滚动条（这是前提），再按需叠：

- **分批渲染**：首屏给 50 条，滚到底再加 50（`ui.Scroll` 的偏移量判断）
- **搜索/过滤**：让用户先缩小范围，比无限加载更省事

不要因为「以后可能上千」就不加滚动条 —— 三十条就已经会溢出了。

---

## 2. 横向溢出：省略号 + 悬停全文

### 2.1 判定

`ui.Text` 显示的内容来自**用户数据或文件系统**时，一律 `.Ellipsis()` + 悬停提示：

- 集合/分组/请求/文档的**名称**
- **路径**（`col.Dir`、`entry.File`）
- **URL、方法 + 路径**、请求头值
- 错误信息、返回体片段

**不需要**：固定文案（「监听地址」「新建请求」）、数字、状态码、单字符标签。

### 2.2 写法：优先 `LabelFor`，其次 `Tooltip`

**列表/树里的行名**（有命中标识的）用 `LabelFor`，让悬停与可访问性统一走树：

```go
ui.Text(c, entry.Name).FontSize(fs(13)).Ellipsis().LabelFor(m.tree.RowID(i))
```

**非树结构里的文字**（表格单元格、详情字段）用 `Tooltip`：

```go
ui.Text(c, item.Path).FontSize(fs(11)).Mono().Ellipsis().Tooltip(item.Path)
```

**两者都要**：`.Ellipsis()` 管「截断」，`LabelFor`/`Tooltip` 管「看全文」。只加 `Ellipsis` 会让用户看到半截
却无可奈何 —— 这比溢出更恼人。

### 2.3 弹性布局配套

省略号要生效，文字所在的行必须有**收缩空间**：

```go
ui.Text(c, name).Grow(2).MinWidth(0).Ellipsis()    // ✓ MinWidth(0) 让它能被压
ui.Text(c, name).Grow(2).Ellipsis()                // ✗ 缺 MinWidth(0)，同级被挤的是别人
```

`MinWidth(0)` 不是可选项：没有它，flex 的最小内容宽度会阻止收缩，省略号永远不出现。

### 2.4 反例

```go
ui.Text(c, entry.Dir).FontSize(fs(10)).Mono().Muted().Grow(3).MinWidth(0).Ellipsis()  // ✓
ui.Text(c, entry.Dir).FontSize(fs(10)).Mono().Muted()                                  // ✗ 长路径撑破行
```

---

## 3. Modal：内容区与按钮区分组

### 3.1 判定

任何带底部按钮（确定/取消/应用/保存）的 Modal，都必须是**三段结构**：

```
┌─ Modal ──────────────────┐
│ 标题（Modal 自带）        │
├──────────────────────────┤  ← 内容区：独立滚动，可无限长
│ Scroll(Grow(1))          │
│   Column(PadRight(gutter))│
├──────────────────────────┤  ← 分隔：内容区不越过这条线
│ [取消] [确定]             │  ← 按钮区：独立分组，不参与滚动
└──────────────────────────┘
```

**判定要点**：

- 内容区是 `ui.Scroll(...).Grow(1)`，**不是**固定高度的 `Column`
- 按钮写在 `ui.Modal` 的**第六个参数**（footer；签名是 `c/open/title/spec/body/footer`，必填），
  不是塞在内容 Column 的末尾
- 内容再长，按钮永远在底部固定可见

### 3.2 模板

```go
// 注意：ui.Modal 的 footer 是必填参数（六参），不是可选的
ui.Modal(c, &m.ui.xxxOpen, "标题", ui.ModalSpec{Width: px(760), Height: px(560)}, func() {
    // 内容区：唯一允许承载长内容的地方
    ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
        ui.Column(c).FillWidth().PadRight(px(scrollbarGutter)).Gap(px(8)).Children(func() {
            // ...
        })
    })
}, func() {
    // 按钮区：独立分组，右对齐
    ui.Row(c).FillWidth().Gap(px(8)).Justify(ui.End).Children(func() {
        if ui.Button(c, "取消").Clicked() { m.ui.xxxOpen = false }
        if ui.Button(c, "确定").Clicked() { c.After(m.applyXxx) }
    })
})
```

### 3.3 反例

```go
// ✗ 按钮塞在内容 Column 末尾：内容一长就被顶到滚动区里，或者被内容盖住
ui.Column(c).FillWidth().Height(px(460)).Children(func() {
    // ...几十行列表...
    ui.Button(c, "确定").Clicked()   // ← 用户根本滚不到
})
```

```go
// ✗ 内容直接铺在 Modal body，没有滚动区
ui.Modal(c, &m.ui.xxxOpen, "标题", spec, func() {
    for _, item := range items {     // ← 条数一多就冲出弹窗
        ui.Text(c, item.Name)
    }
}, footer)
```

---

## 4. 自查清单（提交前逐条过）

复制到 PR 描述里打勾：

```
[ ] 新增/修改的列表是否有滚动区（或条数有硬上限 ≤ 5）
[ ] Modal 内容区是 Scroll(Grow(1))，不是手写 Height
[ ] Modal 按钮在第三个参数里，没塞进内容 Column
[ ] 滚动区内层有 PadRight(px(scrollbarGutter))
[ ] 用户数据 Text 都有 .Ellipsis() + (LabelFor|Tooltip)
[ ] 可收缩的文字行都有 MinWidth(0)
[ ] bash scripts/check.sh 通过（含 uilint）
```

---

## 5. 白名单与例外

个别 Modal 确实不需要滚动（例如只有两行提示的确认框）。**不要为此放宽规则**，在函数上一行写：

```go
// uilint:allow-short — 固定两行提示，没有可变长度的列表
func (m *Model) someTinyDialog(c ui.C) {
```

lint 看到这行标记就跳过该函数的检查。标记必须带原因，空标记视为违规。

---

## 6. 参考实现索引

写新界面前先看这几处，照结构抄比照文档造稳：

| 场景 | 位置 |
|---|---|
| 带滚动的长内容弹窗 | `internal/view/dialogs.go` → `mcpDialog`（最标准）、`mockDialog` |
| Modal 三段结构 + footer 按钮 | 同上，`ui.Modal(..., func(){内容}, func(){按钮})` |
| 列表行的省略号 + LabelFor | `internal/view/tree.go` → `entryRow` / `folderRow` / `rootRow` |
| 表格列的省略号 + MinWidth(0) | `internal/view/panes.go` → `fieldTable`、`dialogs.go` → `mockCollectionList` |
| 横向滚动的分段条 | `internal/view/page.go` → `segmentPitch` + `ui.Scroll(...).Sideways()` |
| 覆盖式滚动条的留白常量 | `scrollbarGutter`（`dialogs.go`，值 14） |

---

## 7. 为什么这样组织

- **`AGENTS.md` 放摘要 + 指针**：agent 每个任务都会读它，但塞不进所有细节（会稀释其它硬规则）
- **本文放细则**：改动 UI 时按需展开，带正反例与代码坐标，不靠记忆
- **lint 放强制**：文档靠自觉，lint 靠机器。`check.sh` 是 agent 提交前的必经之路，
  违反规则的代码跑不过 —— 这才是「自动识别并遵循」的落脚点
- **白名单放例外**：允许合理的破例，但必须写明原因，避免规则被悄悄绕过
