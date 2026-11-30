package syncengine

import (
	"encoding/json"
	"testing"

	collection "github.com/leihenshang/api-doc-go-share/collection"
)

// 契约键必须**始终**出现（哪怕空值）：服务端靠「键存在」判断要不要覆盖对应列，
// 省略就等于「不改」，本地删掉的字段就永远传不出去。
func TestSyncExtraAlwaysEmitsContractKeys(t *testing.T) {
	raw := SyncExtra(&Request{})
	if raw == "" {
		t.Fatal("空请求也该给出 extra JSON")
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("不是合法 JSON：%v（%s）", err, raw)
	}
	for _, key := range []string{
		extraKeyDesc, extraKeySummary, extraKeyHeaders, extraKeyParams,
		extraKeyRetType, extraKeyRetParams, extraKeyRetSample,
		extraKeyBodyType, extraKeyBody, extraKeyBodyForm, extraKeyBodyFields, extraKeyBodyDescs,
		extraKeyAuth, extraKeySettings,
	} {
		if _, ok := got[key]; !ok {
			t.Fatalf("缺契约键 %q：%s", key, raw)
		}
	}
}

// 有内容时按契约形状输出：headers/params 是 JSON 字符串，body 取 raw。
func TestSyncExtraCarriesValues(t *testing.T) {
	req := &Request{Docs: "说明", Summary: "概述"}
	req.HTTP.Method = "POST"
	req.HTTP.URL = "http://x/api"
	req.HTTP.Headers = []collection.KV{{Name: "A", Value: "1", Enabled: true}}
	req.HTTP.Body.Type = "json"
	req.HTTP.Body.Raw = `{"n":1}`

	var got map[string]any
	if err := json.Unmarshal([]byte(SyncExtra(req)), &got); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if got[extraKeyDesc] != "说明" || got[extraKeySummary] != "概述" {
		t.Fatalf("说明/概述没带上：%v %v", got[extraKeyDesc], got[extraKeySummary])
	}
	headers, _ := got[extraKeyHeaders].(string)
	if headers == "" {
		t.Fatalf("headers 应是 JSON 字符串：%v", got[extraKeyHeaders])
	}
	var rows []collection.KV
	if err := json.Unmarshal([]byte(headers), &rows); err != nil {
		t.Fatalf("headers 不是 KV 数组：%v", err)
	}
	if len(rows) != 1 || rows[0].Name != "A" {
		t.Fatalf("headers 内容不对：%+v", rows)
	}
	if got[extraKeyBody] != `{"n":1}` || got[extraKeyBodyType] != "json" {
		t.Fatalf("body 没带上：%v %v", got[extraKeyBody], got[extraKeyBodyType])
	}
}

// Extra 里的扩展字段（脚本 / 断言 / 响应文档）要合并进来，但不能覆盖契约键。
func TestSyncExtraMergesExtraWithoutOverride(t *testing.T) {
	req := &Request{Docs: "真说明"}
	req.Extra = map[string]any{
		"script": "console.log(1)",
		"assert": []any{},
		"desc":   "不该覆盖", // 与契约键同名：以计算值为准
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(SyncExtra(req)), &got); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if got["script"] != "console.log(1)" {
		t.Fatalf("扩展字段没合并进来：%v", got["script"])
	}
	if got[extraKeyDesc] != "真说明" {
		t.Fatalf("契约键被 Extra 覆盖了：%v", got[extraKeyDesc])
	}
}

// 同一份内容两次序列化必须一致（dirty 判定靠它比较）。
func TestSyncExtraIsStable(t *testing.T) {
	req := &Request{Docs: "x"}
	req.HTTP.Headers = []collection.KV{{Name: "A"}, {Name: "B"}}
	req.Extra = map[string]any{"z": 1, "a": 2, "m": 3}
	first := SyncExtra(req)
	for i := 0; i < 20; i++ {
		if got := SyncExtra(req); got != first {
			t.Fatalf("第 %d 次结果不同：\n%s\n%s", i, first, got)
		}
	}
}
