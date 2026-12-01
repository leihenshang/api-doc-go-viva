package view

import (
	"net/url"
	"strings"
)

// 地址栏与「请求参数」表的双向同步。
//
// 一份请求里 query 有两个可能的来源：地址文本 `http.url` 与参数表 `http.params`。
// 发送时 send.build 先把地址自己的 query 解析出来、再把启用的参数行 Add 进去，
// 所以同一个名字如果两边都写着就会发两遍（`?a=1&a=1`）。
//
// 这里定下一条数据流，保证「界面上看到什么就发什么，且只发一遍」：
//
//	加载    地址里的 query 并进参数表，显示用的地址按参数表重建（界面一进来就一致）。
//	参数表  行内容变了就重算地址的 query 段（参数表 → 地址）。
//	地址栏  内容变了就重建参数行（地址 → 参数表），**不改写用户输入的地址**。
//	保存    落盘的 `http.url` 只留 base，query 全在 `http.params` 里。
//
// 两侧互不回写：参数表改地址走 syncURLFromParams，地址改参数表走 syncParamsFromURL，
// 各自只写对方一次，而 viva 的字段把「程序改值」当成非用户编辑（Field.follow），
// 不会触发对方的 Changed()，因此不会来回抖动。
//
// 编码口径：**参数表里存原文，地址栏里是编码形式**，编解码各一次。
//
//	地址 → 参数表   QueryUnescape（不是 PathUnescape：`+` 要还原成空格）。
//	参数表 → 地址   QueryEscape。地址栏是 `名字=值&名字=值` 的文本格式，值里出现
//	                `&`、`=`、`#`、空格会破坏这个结构（`a&b` 会被当成两行、`#` 会
//	                截断），所以显示层必须编码 —— 这是格式约束，不是风格偏好。
//	落盘/发送       参数表里的原文交给 send.build 的 url.Values.Encode，编一次正好。
//	                反过来说，若把 `%E4%B8%AD` 这种已编码文本原样存进参数表，
//	                Encode 会把 `%` 编成 `%25` —— 那才是二次编码。
//
// `{{变量}}` 片段两侧都原样跳过（只跳过片段本身，前后文的普通字符照常编码）：
// 它要留给运行时替换，整段编码后 build 就找不到它了。
// 解码失败（裸 `%`、坏转义）时保留原串继续，不报错不丢行。

// splitAddress 把地址切成 base / query / fragment 三段。
//
// fragment 先切：`#` 之后的一律算 fragment（`a#f?x=1` 是畸形地址，按规范 query
// 属于 fragment，不当参数）。剩下的再看第一个 `?`。
func splitAddress(raw string) (base, query, fragment string, hasQuery bool) {
	raw = strings.TrimSpace(raw)
	raw, fragment, _ = strings.Cut(raw, "#")
	base, query, hasQuery = strings.Cut(raw, "?")
	return strings.TrimSpace(base), query, fragment, hasQuery
}

// baseURL 返回不带 query 的地址（fragment 保留，它属于地址本身）：落盘与发送都用它。
// 参数走 params 段，地址里再留 query 就会拼两遍。
func baseURL(raw string) string {
	base, _, fragment, _ := splitAddress(raw)
	if fragment == "" {
		return base
	}
	return base + "#" + fragment
}

// queryPairs 把 query 段拆成 (名称, 值) 对，两段都按地址语义解码成原文。
//
// 空的 `&` 段直接丢掉，与 formatURL 一个口径。
func queryPairs(query string) [][2]string {
	pairs := make([][2]string, 0, 4)
	for _, part := range strings.Split(query, "&") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, hasValue := strings.Cut(part, "=")
		if !hasValue {
			value = ""
		}
		pairs = append(pairs, [2]string{unescapeQueryPart(name), unescapeQueryPart(value)})
	}
	return pairs
}

// unescapeQueryPart 把一段地址文本还原成原文。
//
// QueryUnescape 把 `+` 读成空格（这正是 query 的语义）；
// 解不开（裸 `%`、`%zz`）就原样留着 —— 宁可让用户看到自己写的字，也不能报错或丢行。
func unescapeQueryPart(text string) string {
	decoded, err := url.QueryUnescape(text)
	if err != nil {
		return text
	}
	return decoded
}

// escapeQueryPart 把参数表里的原文编码成地址文本（`中文`→`%E4%B8%AD`、`a&b`→`a%26b`、
// `a b`→`a+b`）。地址栏显示与代码生成片段都用它：前者要保住 `&`/`=`/`#`/空格的
// 分隔语义，后者拼出来的必须是一段合法地址。
//
// `{{变量}}` 片段原样保留、**只跳过片段本身**，前后文的普通字符照常编码：
// 变量要留给运行时替换（整段编码后 build 的替换器就找不到它了），
// 但 `{{v}} 中文` 这种混写里的空格、中文若不编码，地址又会重新被撑破。
func escapeQueryPart(text string) string {
	if !strings.Contains(text, "{{") {
		return url.QueryEscape(text)
	}
	var out strings.Builder
	out.Grow(len(text))
	rest := text
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			break
		}
		end := strings.Index(rest[start:], "}}")
		if end < 0 {
			// 没有收口的花括号：不是变量，整段按普通文本编码。
			break
		}
		end += start + len("}}")
		out.WriteString(url.QueryEscape(rest[:start]))
		out.WriteString(rest[start:end]) // {{变量}} 原样
		rest = rest[end:]
	}
	out.WriteString(url.QueryEscape(rest))
	return out.String()
}

// renderQuery 把参数行拼成 query 段：只拼启用的、有名字的行，按行顺序，值编码。
// 值为空时只留名字（`?debug`），再解析回来仍是同一行，来回不抖。
func (m *Model) renderQuery() string {
	parts := make([]string, 0, len(m.req.params))
	for _, row := range m.req.params {
		if row == nil || !row.enabled || strings.TrimSpace(row.name) == "" {
			continue
		}
		name := escapeQueryPart(row.name)
		if row.value == "" {
			parts = append(parts, name)
			continue
		}
		parts = append(parts, name+"="+escapeQueryPart(row.value))
	}
	return strings.Join(parts, "&")
}

// syncURLFromParams 把参数表拼回地址栏的 query 段（参数表 → 地址）。
// query 拼在 fragment 之前（`base?a=1#section`），地址为空时不拼，不留孤零零的 '?'。
func (m *Model) syncURLFromParams() {
	base, _, fragment, _ := splitAddress(m.req.url)
	query := m.renderQuery()
	next := base
	if base != "" && query != "" {
		next = base + "?" + query
	}
	if fragment != "" {
		next += "#" + fragment
	}
	if next == m.req.url {
		return
	}
	m.req.url = next
	// 地址栏在这一帧里已经声明过（参数表排在它下面），框里的文字要立刻跟上，
	// 否则界面上会慢一帧——列表里刚敲的 query 在地址栏里看不见。
	m.pushURLToField()
	// 地址栏在这一帧里早就画完了：要一帧重绘才看得见新的 query。
	m.invalidator.Invalidate()
}

// syncParamsFromURL 按地址栏里的 query 重建参数行（地址 → 参数表）。
//
// 同名行复用原来的对象（说明 / 值类型跟着留下），只把值换成地址里的；
// 关掉的行本来就不进地址、地址里也解析不出来，原样留在表尾 ——
// 否则用户在地址栏改一个字，自己关掉的那几行就没了。
func (m *Model) syncParamsFromURL() {
	_, query, _, hasQuery := splitAddress(m.req.url)
	if !hasQuery {
		m.req.params = keepDisabledRows(m.req.params)
		return
	}
	m.req.params = mergeQueryRows(m.req.params, queryPairs(query))
}

// mergeQueryRows 用地址里的 (名称, 值) 对重建参数行。
func mergeQueryRows(rows []*kvRow, pairs [][2]string) []*kvRow {
	used := make([]bool, len(rows))
	out := make([]*kvRow, 0, len(pairs)+len(rows))
	for _, pair := range pairs {
		var row *kvRow
		for i, candidate := range rows {
			if used[i] || candidate == nil || candidate.name != pair[0] {
				continue
			}
			used[i] = true
			row = candidate
			break
		}
		if row == nil {
			row = &kvRow{enabled: true}
		}
		row.enabled = true
		row.name, row.value = pair[0], pair[1]
		out = append(out, row)
	}
	for i, row := range rows {
		if used[i] || row == nil || row.enabled {
			continue
		}
		out = append(out, row)
	}
	return out
}

// keepDisabledRows 留下关掉的行：它们不在地址里，地址里也就没有它们可删。
func keepDisabledRows(rows []*kvRow) []*kvRow {
	out := make([]*kvRow, 0, len(rows))
	for _, row := range rows {
		if row == nil || row.enabled {
			continue
		}
		out = append(out, row)
	}
	return out
}

// mergeLoadedQuery 在打开请求时把地址里的 query 补进参数表。
//
// pairs 已经解码过（queryPairs 干的），参数表里的值也是原文，所以「同名同值」是在
// 同一个口径上比较：老文件「url 里写 %E4%B8%AD、params 里写 中文」不会重复补一行。
// 同名同值的行本来就写着（老文件两边都写，正是重复发送的来源），直接跳过；
// 其余按地址里的顺序追加。这里只做「补」，不删原文件里的行：
// 打开即改数据会让用户莫名其妙地丢东西，清理留给用户真正编辑那一步。
func mergeLoadedQuery(rows []*kvRow, pairs [][2]string) []*kvRow {
	out := rows
	for _, pair := range pairs {
		found := false
		for _, row := range out {
			if row != nil && row.name == pair[0] && row.value == pair[1] {
				found = true
				break
			}
		}
		if found {
			continue
		}
		out = append(out, &kvRow{enabled: true, name: pair[0], value: pair[1]})
	}
	return out
}
