# UI 规范（可判定细则）

> **agent 入口**：[`AGENTS.md`](../../AGENTS.md) 的「UI 规范」一节有摘要与指针；本文是可判定细则。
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

这三条**不是偏好**，是缺陷。第 1–3 节逐条给判定方法与正反例；第 8–11 节是本仓库真实踩过的坑
（状态归属、hover、布局宽度、真窗口验证），都是「按文档写了但依然出错」的那类，值得先扫一眼。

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

### 2.2 写法：全局开关兜底，界面里只留截断

本项目在 `pageConfig()` 里已打开 **`PageConfig.EllipsisTooltips: true`**：所有被 `Ellipsis()` /
`MaxLines()` 截断的文字，悬停会自动浮出全文。所以绝大多数地方只需要：

```go
ui.Text(c, item.Path).FontSize(fs(11)).Mono().Ellipsis().Grow(1).MinWidth(0)
```

树里的行名仍然用 `LabelFor`（它同时服务于树的命中与无障碍）：

```go
ui.Text(c, entry.Name).Ellipsis().LabelFor(m.tree.RowID(i))
```

**不要手工拼 `Hit(...).Tooltip(...)` 来模拟这个效果**，两个坑都已经踩过：

- `Tooltip` 要求元素有身份，`ui.Text` 没有 → 直接 `.Tooltip()` 会 panic
  （`ui: Tooltip needs an element with an identity: a control, or a container given Hit`）
- 给「已经可点的行」里的文字加 `Hit` 会抢走行的 `Clicked()`（历史列表里点行失效）

单处需要显式控制时用框架的组合：`ui.Text(...).Ellipsis().EllipsisTooltip(true)`，
容器上也可以 `ui.Table(...).EllipsisTooltip(true)`。

**两者都要**：`.Ellipsis()` 管截断，悬停机制管看全文。只截断不给看，比溢出更恼人。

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
| 菜单状态统一入口（n 选 1） | `internal/view/tree.go` → `openTreeMenu` |
| 悬停判断（不能用 ui.Button） | `internal/view/tree.go` → `entryRow` / `rootRow` / `folderRow` |
| 规则检查器本身 | `internal/view/uilint_test.go`（`TestUIRules`） |

---

## 7. 为什么这样组织

- **`AGENTS.md` 放摘要 + 指针**：agent 每个任务都会读它，但塞不进所有细节（会稀释其它硬规则）
- **本文放细则**：改动 UI 时按需展开，带正反例与代码坐标，不靠记忆
- **lint 放强制**：文档靠自觉，lint 靠机器。`check.sh` 是 agent 提交前的必经之路，
  违反规则的代码跑不过 —— 这才是「自动识别并遵循」的落脚点
- **白名单放例外**：允许合理的破例，但必须写明原因，避免规则被悄悄绕过

---

## 8. 状态归属：一个标志只能有一个主人

这一节不是「样式」，但它造成的界面问题比样式多得多，且都在本仓库真实发生过。

### 8.1 n 个控件共享一个状态标志时，用统一入口写全部归属标记

**现象**：点集合行的 `⋯`，菜单下面还叠着一个请求行的菜单。

**根因**：树里有三种菜单（集合 / 条目 / 分组），共用一个 `m.menuOpen`，但各自的「我是谁」标记
（`menuRoot` / `menuEntry` / `menuFolder`）在各自的调用点两两互清：

```go
// ✗ 各自为战：3 个菜单需要 3 对互清，漏一对就复发（修了两轮才干净）
m.menuEntry = ""        // 集合行打开时清条目
m.menuRoot = -1         // 条目行打开时清集合
// 分组行呢？没人清 → 叠加
```

**做法**：一个入口同时写全部标记，调用点只管说「我要开哪个」：

```go
func (m *Model) openTreeMenu(root int, entryFile, folderKey string) {
	m.menuRoot, m.menuEntry, m.menuFolder = root, entryFile, folderKey
	m.menuOpen = true
}
```

**推广**：只要出现「N 个控件共享一个 open/active/selected 标志」，就要求一个统一入口一次性写全部归属，
不允许在各调用点两两互清 —— 组合数是 N×(N-1)，一定漏。

### 8.2 可见性判断必须带上「是否还开着」

```go
// ✗ 标记在菜单关闭后仍然留着（这是对的，下次打开要覆写），但判断只看标记 → 图标永远亮着
entryMenuVisible(..., m.menuEntry == entry.File)

// ✓ 带上 menuOpen：关闭后立刻回到不可见
entryMenuVisible(..., m.menuOpen && m.menuEntry == entry.File)
```

**现象是「菜单关掉了，行尾 `⋯` 却赖着不走」**，肉眼容易当成「hover 没退出」，其实是状态残留。

### 8.3 切换上下文要清掉上一个上下文的状态

- 请求体从 `json` 切到 `text`，仍显示「JSON 解析失败」→ 切换时清 `m.bodyErr`
- 打开集合菜单时，残余的 `menuEntry` 让请求行菜单也一起画 → 见 8.1

**判定**：状态里凡是「与当前选中项/当前类型相关」的字段，在切换入口处清空。只管设不管清的字段迟早串味。

### 8.4 同一个面板不要同时服务两种语义

请求体字段表（字段名/类型/必填/示例）原本在 `none`/`text`/`form`/`multipart` 下都渲染：

- `form` 下与「表单字段」表并存，用户看到两套表
- `text` / `none` 下没有 JSON 结构可描述，纯粹是噪声

**做法**：只在有语义的类型下渲染（`if m.req.bodyType == "json"`）。数据保留、只是不显示。

**推广**：一个区块如果只对部分模式有意义，就按模式开关它，不要「一直在那儿」。

---

### 8.5 不可撤销的操作不要用 popconfirm

实测：`popconfirm` 的小气泡在「Modal + 滚动区」这层叠下**按钮接不到点击** —— 点「确认清空」
会穿透到底下的列表行（历史弹窗里触发的是「地址已复制到剪贴板」，用户看到的就是
「清空没生效」）。框架文档也写了：

> It is for a **cheap, local** question; a consequence that cannot be undone,
> or one the user must not click through, belongs in `ui.AlertDialog`.

`ui.AlertDialog` 本项目用不了（由 components 画在 widget 层，headless Snapshot 里既没有文字也没有
命中区，见 `deleteFolderDialog` 的注释），所以统一用**自建确认 Modal**：

```go
// 触发
if ui.Button(c, "清空历史").Clicked() { c.After(func() { m.ui.historyClearOpen = true }) }

// 独立弹窗：按钮是普通 ui.Button，无头用例点得到、真窗口不穿透
ui.Modal(c, &m.ui.historyClearOpen, "清空请求历史", ui.ModalSpec{}, func() {
    ui.Text(c, "本机保存的全部请求历史会被删除。").FontSize(fs(12))
}, func() {
    ui.Row(c).FillWidth().Gap(px(8)).Justify(ui.End).Children(func() {
        if ui.Button(c, "取消").Clicked() { m.ui.historyClearOpen = false }
        if ui.Button(c, "清空").Destructive().Clicked() {
            c.After(func() { m.ui.historyClearOpen = false; m.clearHistory() })
        }
    })
})
```

**判定**：不可撤销（清空 / 删除 / 覆盖），或确认动作发生在弹窗、滚动区附近 → 独立 Modal。
popconfirm 只用于「随手可改」的小确认，且避开滚动区与 Modal 内部。

---

## 9. 交互元素与 hover（Viva 特有约束）

### 9.1 要做悬停判断，不能用 `ui.Button`

`ui.Button` 内部会自己取一批 ID（图标、文本各占一个），外部拿到的 `ui.ID(c)` 和它的 Hit ID 对不上，
`canvas.Hovered() == moreID` 永远不成立。

```go
// ✗ 悬停判断永远不生效
moreID := ui.ID(c)
more := ui.Button(c, "更多").Icon(IconEllipsis)

// ✓ 自绘 Hit 行（tree.go 的 entryRow / rootRow / folderRow 都是这个写法）
moreID := ui.ID(c)
more := ui.Row(c).Size(px(22), px(22)).Hit(moreID, "更多 "+name)
more.Children(func() { ui.Icon(c, IconEllipsis).Size(px(14), px(14)).StateFrom(more) })
if h := c.Canvas(); h != nil && h.Hovered() == moreID { /* 悬停中 */ }
```

### 9.2 「悬停才显示」= 元素常声明 + 只切 `Opacity`

如果按「只有悬停时才声明这个元素」来写，指针一移上去 `Hovered()` 就变成别的元素，元素消失，
指针落回父容器，元素又出现 —— **看上去一直在闪**。

正确做法：元素每帧都声明，只改不透明度；可见性判断见 8.2。

### 9.3 需求歧义先确认：「移入显示」是显隐还是展开？

本仓库在这个词上理解错过两次（先改成菜单悬停展开，又改到树顶），实际要的是
**图标平时隐形、指针落在行上才出现，菜单仍靠点击**。涉及「显示/展开/弹出」的需求，
先问清是**元素显隐**还是**浮层展开**。

---

## 10. 布局宽度：别和自动布局对抗

### 10.1 一行放不下的按钮，追加到末尾靠「⋯」收纳

概览页动作行的可用宽度按 `measure()` 估算（图标 + 内距 + 文字宽），估算本身有 1–2px 误差。
**新加的动作一律追加到 `overviewActions` 末尾**：

- 放得下就显示
- 放不下会自动收进「⋯ 更多动作」，不挤占行内宽度

实测：把一个新动作插到中间，最后一个按钮会压出右边界 2px（`TestMCPContentKeepsClearOfScrollbar`
量得出来）；追加到末尾就不会。

### 10.2 省略号生效的隐形前提

见 2.3：`Grow(N)` 必须配 `MinWidth(0)`，否则 flex 的最小内容宽度阻止收缩，`Ellipsis()` 形同虚设。

---

## 11. 真窗口验证的三个坑（会影响「到底改对没有」的结论）

### 11.1 截图坐标要换算

`ViewImage` 显示大图时会**缩放**（例如 1500×1000 的裁剪显示成 1080×720）。按显示图里量到的像素去
`xdotool` 点击会偏 20–30%，点空甚至点到遮罩上把弹窗关掉。

**换算**：物理坐标 = 裁剪原点 + 显示图坐标 × (裁剪宽 / 显示宽)。或者先 `identify 图` 确认实际尺寸，
再按比例算。

### 11.2 分不清窗口归属，先看 pid

机器上可能同时跑着几个实例（用户自己的 + 验证用的）。点错窗口会让你以为「改的没生效」。

```bash
for w in $(xdotool search --name "API-DOC-GO"); do echo "win=$w pid=$(xdotool getwindowpid $w)"; done
```

验证例程：用独立 `XDG_CONFIG_HOME`（如 `/tmp/viva-verify`）+ 独立端口启动，只操作**自己那个 pid**
的窗口。

### 11.3 坐标固定值不要跨重启复用

窗口位置、DPI 缩放、是否全屏都会改变物理坐标。每次重启重新取窗口 ID 与几何，再截图定位元素。
