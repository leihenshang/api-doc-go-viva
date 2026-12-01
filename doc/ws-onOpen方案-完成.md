# WebSocket `onOpen` 实施方案

2026-12-01。目标：连上后自动发一条（或几条）初始消息，覆盖订阅类接口的常见形态。

---

## 一、字段放哪：顶层 `ws:` 段

```yaml
info:
  name: 实时行情
  type: websocket
  seq: 1
http:
  method: GET
  url: "{{host}}/ws/ticker"
  body:
    type: none
ws:
  onOpen:
    - '{"type":"subscribe","channel":"ticker"}'
    - '{"type":"auth","token":"{{token}}"}'
```

**为什么不用 `settings`**：那里放的是超时 / 重定向 / TLS 这类「怎么连」的开关；
`onOpen` 是「连上之后干什么」，属于协议行为，混进去会让 `settings` 的语义变模糊。

**为什么不复用 `http.body`**：HTTP 的 body 是请求体，WS 的 onOpen 是**连接建立后的第一帧**。
语义不同，而且 WS 也不需要「请求体」。

### 关键：不需要改共享模块

`collection.RequestFile` 里已经有：

```go
Extra map[string]any `yaml:"-"`
// knownTopLevel = {info, meta, http, grpc, docs, settings}
// UnmarshalYAML 把不认识的顶层键收进 Extra
```

`ws` 不在 `knownTopLevel` 里 → **自动进 `Extra["ws"]`** ✓

好处：
- 共享模块（Wails 版也在用）**一行不改**
- Wails 版读到带 `ws:` 的文件，会把它当未知字段**原样保留并写回**，不会被抹掉
- 流式能力只在新版生效，老版打开不报错

---

## 二、读取与容错

`Extra["ws"]` 的类型是 `any`，YAML 解出来通常是 `map[string]any`。要容错三种形态：

```go
// internal/explorer 或 view 层的一个小函数
func wsOnOpen(file *collection.RequestFile) []string {
    if file == nil || file.Extra == nil {
        return nil
    }
    block, ok := file.Extra["ws"].(map[string]any)
    if !ok {
        return nil
    }
    switch v := block["onOpen"].(type) {
    case []any:      // 最常见：YAML 列表
        out := make([]string, 0, len(v))
        for _, item := range v {
            if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
                out = append(out, s)
            }
        }
        return out
    case string:     // 手写时可能只写一行
        if strings.TrimSpace(v) != "" {
            return []string{v}
        }
    }
    return nil
}
```

**取值走变量替换**：`{{token}}` 这类要跟地址一样解析 ✓ 在 `ConnectWS` 里用 `plan.Vars` 替换。

**跳过空行**：编辑区里留空行是常见的，不能当成「发一个空消息」。

---

## 三、发送时机

在 `ConnectWS` 成功之后、`ReadLoop` 之前：

```go
func ConnectWS(ctx, plan) (*WSConn, Outcome, error) {
    ...握手成功...
    conn := &WSConn{...}
    // 连上先把 onOpen 的发出去
    for _, msg := range wsOnOpen(plan.File) {
        resolved, _ := Resolve(msg, plan.Vars)   // 变量替换，与地址同一套
        if err := conn.Send(ctx, resolved); err != nil {
            // 不中断：发不出去也要让读循环跑起来，错误交给上层提示
            return conn, handshake, fmt.Errorf("发送初始消息: %w", err)
        }
    }
    return conn, handshake, nil
}
```

**发不出去怎么办**：返回 conn 和 handshake，同时带 error。上层（`model`）应该**继续读**（连接是好的），只把错误显示出来 —— 订阅失败不代表收不到消息。

**重连时也重发**：`onOpen` 的语义就是「每次连上都发」，重连后不重发会导致订阅丢失。这是**必须**的，不是可选。

---

## 四、UI

### 4.1 请求页（`type: websocket` 时）

地址栏下方加一块「连接后自动发送」：

```
连接后自动发送
┌──────────────────────────────────────────┐
│ {"type":"subscribe","channel":"ticker"}  │
│ {"type":"auth","token":"{{token}}"}      │
└──────────────────────────────────────────┘
  每行一条，连上（含重连）后按顺序发送
```

- 用 `ui.TextArea`（多行），一行一条
- 换行即换消息，不做 JSON 校验（有些协议不是 JSON）
- 空行跳过

### 4.2 事件流里的呈现

发出去的初始消息也要在事件流里可见，且**标出来源**：

```
0.00s  已连接
0.00s  → text  {"type":"subscribe",...}   (初始)
0.01s  text    {"type":"subscribed"}
```

在 `StreamEvent` 上加一个 `Initial bool`，`sent` 行的标签从 `→ text` 变成 `→ text (初始)`。
**理由**：用户需要分清「这条是我手点的」还是「连上自动发的」，否则排查订阅问题时看着像自己发过。

---

## 五、保存

写回请求文件时，把编辑区的所有非空行写进 `Extra["ws"]["onOpen"]`。

**写回顺序已确认**（读共享模块的 `MarshalYAML`）：

```go
// Extra 保存未被识别的顶层字段，写回时必须带回去（Bruno 兼容）。
// MarshalYAML 编码请求文件并追加 Extra 中的未知字段（按字段名排序，输出稳定）。
func (f RequestFile) MarshalYAML() (any, error) {
    return marshalWithExtra(plain(f), f.Extra)
}
```

已知字段按固定顺序，`Extra` 的键按名字排序追加在后面 —— 所以 `ws:` 落在文件末尾，
**不会打乱已有字段**，而且每次写出的位置稳定（不会在 diff 里来回跳）。

**空值时删键**：`onOpen` 全空 → 从 `Extra` 里删掉 `ws` 键，不写 `ws:\n  onOpen: []` 这种空壳（与项目里「为空的段删键」的约定一致）。

---

## 六、测试

| 场景 | 用例 |
|---|---|
| 读：`[]any` 列表 | 两条消息原样读出 |
| 读：单行字符串 | 当成一条 |
| 读：空列表 / 空字符串 | 返回 nil |
| 读：含空行的列表 | 跳过空行 |
| 发：连上后按序发送 | 假 WS 服务端记录收到的帧，断言顺序与内容 |
| 发：变量替换 | `{{token}}` 被替换成环境值 |
| 重连：每次连上都重发 | 断开式服务端，断言第二次连接也收到 onOpen |
| 保存：写回后能读回 | 往返一致；全空时删键 |

**最大的一条是「重连重发」** —— 这是 onOpen 最容易漏的地方，也是订阅类接口最容易踩的坑。

---

## 七、风险

| 风险 | 处理 |
|---|---|
| `Extra` 序列化顺序 | ✅ 已确认：追加在末尾、按名字排序、输出稳定 |
| 老文件没有 `ws` 键 | 读到 nil 就跳过，零影响 |
| Wails 版删掉 `ws` 键 | 它按未知字段保留，不会删；但**要实测一次**（用带 `ws:` 的文件在两版各打开保存一遍） |
| onOpen 里有敏感值（token） | 落到请求文件是明文 ✗ 与现有 `secrets` 机制不一致。**首版接受**，文档里注明；后续可支持 `ws.onOpenSecret` 引用环境变量 |
| 发初始消息失败 | 不中断读循环，只在事件流末尾提示 |

---

## 八、工作量

| 步骤 | 内容 | 规模 |
|---|---|---|
| 1 | `wsOnOpen` 读取 + 容错 | ~40 行 + 4 用例 |
| 2 | `ConnectWS` 里发送 + `Initial` 标记 | ~15 行 |
| 3 | 请求页编辑区（TextArea + 保存） | ~50 行 |
| 4 | 事件流标签 `(初始)` | ~5 行 |
| 5 | 重连重发 + 用例 | 已有循环，加一行 + 1 用例 |

**一轮能做完**，核心是第 1、2 步，UI 是常规活。

---

## 九、一个建议

**先做 1、2、5（后端能力 + 重连重发），UI 后补**。

理由：`ws:` 段可以直接手写进请求文件，AI 通过 MCP 也能写（`save_request` 改的是已知字段，但 `Extra` 会原样保留）。
后端通了之后，「连上自动订阅」这个能力立刻可用，UI 只是让手写变点击。
