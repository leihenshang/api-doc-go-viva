# Cookie 与历史记录 —— 实测记录（2026-11-29）

环境：viva v0.6.10，配置目录 `$XDG_CONFIG_HOME/api-doc-viva`。
测试方式：真窗口启动 + 点树里的请求 + 点「发送」+ 查 `cookies.json` / `history.jsonl` / 本地服务的收包日志。
测试集合 `/tmp/cookie-test`（4 条请求：设 cookie / 回显 / 短命 cookie / 清 cookie），
配套一个记录 `Cookie` 请求头的本地服务（`127.0.0.1:8900`）。

## 场景结果

| # | 场景 | 操作 | 结果 |
|---|---|---|---|
| 1 | Cookie 写入 | `/set` 回 `Set-Cookie: sid=abc123; Max-Age=3600` | ✅ `cookies.json` 出现 `sid`，带 `expires` |
| 2 | Cookie 读取 | 发 `/echo` | ✅ 服务端收到 `Cookie: sid=abc123` |
| 3 | 持久化（未过期） | 重启应用再发 `/echo` | ✅ 仍带上 `sid` |
| 4 | 保存期内过期 | `/short` 设 `Max-Age=2`，4 秒后 `/echo` | ✅ jar 已丢弃 `temp`，只带 `sid` |
| 5 | **跨重启过期** | 设 `Max-Age=2` → 重启 → `/echo` | ❌ 原本会**复活** → 已修 → 修复后 ✅ 不再带上 |
| 6 | Cookie 清除 | `/clear` 回 `Max-Age=0` 后 `/echo` | ✅ cookie 消失，`cookies.json` 变 `{"cookies":[]}` |
| 7 | 历史保存 | 每发一次请求 | ✅ `history.jsonl` 追加一条，字段齐全（time/method/url/status/durationMs/size/name/file/dir） |
| 8 | 历史加载 | 重启应用 | ✅ 11 条记录都在，最新一条是刚才的 `/echo` |
| 9 | 历史清理 | — | ⚠️ 走单测覆盖（`history.Clear()`），界面入口本次没点 |

## 修掉的问题：Cookie 过期时间不落盘，重启后过期令牌复活（中）

**复现**：请求一个会下发 `Set-Cookie: temp=xyz; Max-Age=2` 的接口 → 立刻重启应用 → 等 3 秒 → 再发请求。

**预期**：`temp` 早已过期，不该被发送。
**实际**：仍然带上了 —— 重启后它变成了「永不过期的会话 cookie」。

**根因**（两处，缺一不可）：

1. `cookies.json` 只存 `url / name / value`，**没有过期时间**；
   `Open()` 恢复时构造的 `http.Cookie` 也不带 `Expires` → 语义退化成会话 cookie。
2. 想补这个字段时发现**拿不到**：标准库 `cookiejar.Jar.Cookies()` **不返回 `Expires`**
   （内部只在过滤时用），所以只能从响应的 `Set-Cookie` 头自己记。

**修复**（`internal/send/cookies.go` + `send.go`）：

- 新增进程内的过期表 `expiries[host + "\x00" + name] = unix`，
  `recordSetCookies(u, resp.Cookies())` 在每次收到响应后按 `Max-Age` / `Expires` 更新
  （`Max-Age < 0` 视为立即过期，都没有则是会话 cookie）
- `storedCookie` 增加 `expires` 字段，`persist()` 从过期表取值写入
- `Open()` 读到 `expires` 时：已过期直接跳过（不恢复），未过期则记回过期表继续沿用

**验证**：

- `cookies.json` 现在写成
  `{"url":"http://127.0.0.1:8900","name":"temp","value":"xyz","expires":1795955654}`
- 重启后发 `/echo` → 服务端收到的 `Cookie` 头为空（过期的不复活）
- 有效期内（`Max-Age=3600`）重启后仍正常带上

用例 `TestCookieExpiryPersistsAndExpiredDropped`：一条 `Expires` 1 小时后、一条会话 cookie；
断言文件里有 `expires`；把那条的过期时间改到过去再 `Open`，断言只剩会话 cookie。

## 顺带确认的两件事

- **历史只记界面发送**：`history.Append` 只在 `internal/view/model.go` 的发送回调里调用，
  MCP 的 `send_request` 不写历史（它有独立的 `mcp-audit.jsonl`）。这是有意分开的，不算缺陷。
- **配置目录**：`settings.Dir()` 尊重 `XDG_CONFIG_HOME`，测试时指到 `/tmp/viva-mcp` 完全隔离，
  不碰用户真实的 `~/.config/api-doc-viva`。

## 测试方法上的一个教训

第一次点「发送」时点错了坐标（点在「⋯」和发送按钮之间），服务端日志里那条 `/set` 其实是
我自己验证服务时的 `curl`，于是误判成「发了请求但 cookie 和历史都没落盘」。
后来按窗口右缘重新定位按钮（x≈2495）才走对。

**教训**：截图坐标要按被裁剪图的实际像素算，别依赖模型看到的缩放后位置。

---

# 历史面板的界面问题（2026-11-29 补）

## 现象

历史记录列表**没有滚动、也没有分页**：

```go
ui.Column(c).FillWidth().Height(px(400)).Gap(px(6)).Children(func() {
    // 清空按钮行
    // 搜索框
    for _, record := range m.ui.historyRows {   // ← 300 条全堆进 400 高的 Column
        ...
    }
})
```

`history.Max` 是 300，300 行（每行 6~7 个元素）直接铺在固定 400 高的列里，
超出部分被裁掉、下面的条目根本看不到；一次渲染两千多个节点，打开也慢。

## 改法（`internal/view/dialogs.go`）

1. **列表放进定高滚动区**（与 MCP 面板同一套写法）：

```go
ui.Scroll(c).Grow(1).FillWidth().Scrollbars().Children(func() {
    ui.Column(c).FillWidth().PadRight(px(scrollbarGutter)).Gap(px(6)).Children(func() {
        for ... { 行 }
        if skipped > 0 { 「还有 N 条没显示，用上面的搜索缩小范围。」 }
    })
})
```

`PadRight(scrollbarGutter)` 给滚动条留位置，否则它压在「详情」按钮那一列上。

2. **一次最多铺 100 条**（`historyVisibleMax`），剩下的提示用搜索缩小范围 ——
   300 条全渲染既慢又没意义。

## 实测（造了 300 条历史）

- 打开面板：只显示前 100 条，滚轮可滚
- 滚到最底：最后一条是 `item/99`，下方出现「还有 200 条没显示，用上面的搜索缩小范围。」
- 内容完全落在面板内，不再溢出
- 滚动条在面板右缘渲染为浅灰细条（viva 主题的默认样式，5px 左右、颜色 229 灰），
  滚动时会跟着移动

## 已知限制

滚动条的宽度和颜色由 viva 主题决定，`ui.Scroll(...).Scrollbars()` 没有样式参数可调，
所以它看起来比常见的桌面滚动条细、淡。要和 MCP 面板保持一致就沿用了默认样式；
真要更醒目得等 viva 暴露滚动条样式，或者自己画一条。

## 又两处界面问题（2026-11-29 二补）

### 1. 「关闭」按钮压在历史列表上

**现象**：滚到最底时，「关闭」按钮正好盖在列表最后一行 / 「还有 N 条」提示上。

**原因**：对话框 body 是 `ui.Column(...).Height(px(400))` **固定高**，
而 Modal 的外框只有 500 高 —— 400 的 body 顶到了 footer 的位置，
footer 于是压在 body 的最后一行上。

**修复**：body 改 `.Grow(1)`，占满 header 与 footer 之间剩下的空间，footer 自然排在下面。

**验证**：滚到最底，「item/99」与「还有 200 条没显示…」完整可见，「关闭」按钮单独一行在右下。

### 2. 清空确认气泡会跨次残留

**现象**：点「清空历史」把确认气泡打开后，不确认、直接关掉对话框，再打开「请求历史」，
气泡「清空请求历史？」还挂在那里。

**原因**：气泡状态是 model 字段 `m.historyConfirm`，`openHistory()` 只重置了搜索词与提示，
没重置它 —— `popconfirm` 的 open 状态留着，下次一画就自己冒出来。

**修复**：`openHistory()` 里 `m.historyConfirm = popconfirm.New()`，每次打开都从干净状态开始
（与「搜索词清空」同一个理由）。

**验证**：开气泡 → Esc 两次关窗 → 重开历史，气泡不在，列表从第一条开始、搜索框为空。
