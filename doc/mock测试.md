# 接口 Mock —— 实测记录（2026-11-29）

环境：viva v0.6.10，mock 监听 `127.0.0.1:2038`（默认 2027，本次换端口避免旧实例干扰）。
测试方式：真窗口 + curl，测试集合 `/tmp/mock-test`（4 条请求：规则覆盖 / 同路径多方法 / 字段示例 / 延迟）。

## 场景结果

| # | 场景 | 结果 |
|---|---|---|
| 1 | `GET /__mock/routes` | ✅ 4 条，带 `method/path/name/file`，配了规则的还带 `status`、`delayMs` |
| 2 | 命中（规则覆盖） | ✅ `201 Created` + `X-Mock: api-doc-go` + 规则里的 body |
| 3 | 同路径换方法 | ❌ `Allow` 只列一个方法且顺序随机 → **已修** |
| 4 | 路径不存在 | ✅ 404 + `no mock for GET /nope（GET /__mock/routes 看全部）` |
| 5 | 尾斜杠 `/api/users/` | ✅ 201，与不带斜杠等价 |
| 6 | 查询串 `?page=2&x=1` | ✅ 201，query 不参与匹配 |
| 7 | 无 mock 段（字段生成） | ✅ `{"id": 7, "name": "张三", "active": true}`，数字不加引号、布尔给 true |
| 8 | `delayMs: 800` | ✅ 实测 0.80s |
| 9 | 根路径 `/` | ✅ 404 + 提示 |
| 10 | 中文 / 大小写路径 | ✅ 分别 404（桩里没有，且路径区分大小写） |
| 11 | 超长路径（2000 字符） | ✅ 404，不崩 |
| 12 | 双斜杠 `//api/users` | ✅ 307（标准库 cleanPath 重定向） |
| 13 | 小写方法 `get` | ✅ 201（服务端统一转大写） |
| 14 | 路由清单在多轮请求后 | ✅ 仍 4 条，Reload 正常 |

## 修掉的问题：405 的 `Allow` 只列一个方法（低-中）

**复现**：`/api/users` 同时有 GET 与 POST 两个桩，用 OPTIONS 或 PUT 请求它。

**实际**：`Allow: POST` —— 只列了一个；再请求一次可能变成 `Allow: GET`（map 遍历顺序随机）。
客户端按 `Allow` 判断可用方法会得出错误结论。

**原因**：`serve()` 里遍历 `s.bodies`（map）命中第一个就 `return`。

**修复**（`internal/mock/mock.go`）：收集**全部**匹配方法，`sort.Strings` 后逗号连接：

```diff
- for existing := range s.bodies {
-     if strings.HasSuffix(existing, " "+path) {
-         w.Header().Set("Allow", strings.TrimSuffix(existing, " "+path))
-         ...
+ var allowed []string
+ for existing := range s.bodies {
+     if strings.HasSuffix(existing, " "+path) {
+         allowed = append(allowed, strings.TrimSuffix(existing, " "+path))
+     }
+ }
+ if len(allowed) > 0 {
+     sort.Strings(allowed)
+     w.Header().Set("Allow", strings.Join(allowed, ", "))
```

**验证**：`OPTIONS /api/users` 与 `PUT /api/users` 都返回 `Allow: GET, POST`；
命中路径仍然 201，其他场景无变化。用例 `TestMockAllowListsEveryMethod`（给同一路径补一个 DELETE 桩，
断言 `Allow: DELETE, GET`）。

## 观察项（未改，都不是缺陷）

1. `%2F` 会被解码后参与匹配（`/api/users%2F1` 命中 `/api/users/1`）—— 标准库 `r.URL.Path` 的默认行为
2. `//path` 返回 307 —— 标准库 mux 的 cleanPath 重定向，客户端跟随即可
3. HEAD 到只有 GET 的路径返回 405 —— 桩严格要求方法一致，不做 HEAD→GET 的隐式转换
4. 小写 `get` 被当成 GET —— 服务端统一大写，宽容处理

## 一个数据格式提醒（不是 bug）

生成示例 JSON 读的是字段的 **`example`** 键（`collection.BodyField.Example`）。
我第一版 fixture 写成了 `value`，结果 body 全是类型默认值（`0` / `"示例"`），一度以为是 bug ——
实际是测试数据写错了。真正想看自定义示例值，请求文件里要写：

```yaml
http:
  body:
    type: json
    fields:
      - name: id
        type: number
        example: "7"
```
