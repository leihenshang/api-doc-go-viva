package syncengine

// 文档图片资源的双向改写。
//
// 服务端的图片地址是 /uploads/<hash>（或同源绝对地址），本地是 /doc-assets/<hash>
// 加一份 <集合>/assets/<hash> 的实体。同步时两边要互相换：
//   拉取：把服务端地址下载到本地 assets/，正文改成本地地址
//   推送：把本地地址对应的文件传上去，正文换成服务端地址
//
// 换不动的一律保留原 URL 并记进 Report.Errors —— 正文本身照常同步，
// 失败项下一轮会重试（内容寻址，重传同一份无害）。

import (
	"fmt"
	"strings"
)

const (
	serverUploadPrefix = "/uploads/"
	serverFilePrefix   = "/api/file/"
)

// localizeContent 把正文里指向同步服务端的图片换成本地地址（顺手下载到 assets/）。
func (e *Engine) localizeContent(content string, rep *Report) string {
	urls := DocImageURLs(content)
	if len(urls) == 0 {
		return content
	}
	repl := make(map[string]string, len(urls))
	for _, raw := range urls {
		if _, done := repl[raw]; done {
			continue
		}
		if strings.HasPrefix(raw, DocAssetURLPrefix) {
			continue // 已经是本地形态（旧版本落盘的内容）
		}
		if !e.isServerImageURL(raw) {
			continue // 外链不动：不把令牌发给第三方域名
		}
		hash, err := e.storeRemoteAsset(raw, rep)
		if err != nil {
			if rep != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("文档图片 %s 未能本地化：%v", raw, err))
			}
			continue
		}
		repl[raw] = DocAssetURL(hash)
	}
	for src, dst := range repl {
		content = strings.ReplaceAll(content, src, dst)
	}
	return content
}

// serverizeContent 把正文里的本地图片地址换成服务端地址（必要时先上传）。
func (e *Engine) serverizeContent(content string, rep *Report) string {
	if !strings.Contains(content, DocAssetURLPrefix) {
		return content
	}
	var b strings.Builder
	rest := content
	for {
		index := strings.Index(rest, DocAssetURLPrefix)
		if index < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:index])
		rest = rest[index:]
		hash, ok := leadingAssetHash(rest[len(DocAssetURLPrefix):])
		if !ok {
			// 不是合法 hash（可能是文档里的示例文字）：原样输出前缀，继续往后找
			b.WriteString(rest[:len(DocAssetURLPrefix)])
			rest = rest[len(DocAssetURLPrefix):]
			continue
		}
		url := e.Bind.AssetURLs[hash]
		if url == "" {
			uploaded, err := e.uploadLocalAsset(hash, rep)
			if err != nil {
				if rep != nil {
					rep.Errors = append(rep.Errors, fmt.Sprintf("文档图片 %s 未能上传：%v", hash, err))
				}
				b.WriteString(DocAssetURLPrefix + hash)
				rest = rest[len(DocAssetURLPrefix)+len(hash):]
				continue
			}
			url = uploaded
		}
		b.WriteString(url)
		rest = rest[len(DocAssetURLPrefix)+len(hash):]
	}
	return b.String()
}

// storeRemoteAsset 下载一张服务端图片并按内容寻址落盘，返回 hash。
func (e *Engine) storeRemoteAsset(raw string, rep *Report) (string, error) {
	data, err := e.CLI.FetchAsset(raw)
	if err != nil {
		return "", err
	}
	hash, err := e.Coll.SaveAsset("", data)
	if err != nil {
		return "", err
	}
	// 记住「hash → 服务端 URL」：推送时直接把原地址写回去，不必再传一次。
	if e.Bind.AssetURLs == nil {
		e.Bind.AssetURLs = map[string]string{}
	}
	if _, exists := e.Bind.AssetURLs[hash]; !exists {
		e.Bind.AssetURLs[hash] = raw
		_ = SaveBind(e.Coll.Dir, e.Bind)
		if rep != nil {
			rep.Assets++
		}
	}
	return hash, nil
}

// uploadLocalAsset 上传一张本地图片，返回服务端 URL（并记进绑定）。
func (e *Engine) uploadLocalAsset(hash string, rep *Report) (string, error) {
	data, err := e.Coll.ex.LoadAsset(hash)
	if err != nil {
		return "", err
	}
	// 文件名只用于服务端校验扩展名：按内容嗅探类型，嗅不出来就当 png。
	name := hash + assetExt(SniffImageMime(data))
	url, _, err := e.CLI.UploadAsset(data, name)
	if err != nil {
		return "", err
	}
	if e.Bind.AssetURLs == nil {
		e.Bind.AssetURLs = map[string]string{}
	}
	e.Bind.AssetURLs[hash] = url
	_ = SaveBind(e.Coll.Dir, e.Bind)
	if rep != nil {
		rep.Assets++
	}
	return url, nil
}

// assetExt 按 MIME 给个扩展名（服务端要校验）。
func assetExt(mime string) string {
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".png"
	}
}

// leadingAssetHash 从 URL 前缀之后取出 64 位 hex（后面不能紧跟 hex，避免截断更长的串）。
func leadingAssetHash(s string) (string, bool) {
	if len(s) < 64 {
		return "", false
	}
	hash := s[:64]
	if !ValidAssetHash(hash) {
		return "", false
	}
	if len(s) > 64 && isHexByte(s[64]) {
		return "", false
	}
	return hash, true
}

func isHexByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

// isServerImageURL 判断是否指向同步服务端的图片（相对 /uploads、/api/file，或同源绝对地址）。
func (e *Engine) isServerImageURL(raw string) bool {
	if strings.HasPrefix(raw, serverUploadPrefix) || strings.HasPrefix(raw, serverFilePrefix) {
		return true
	}
	if !strings.Contains(raw, "://") {
		return false
	}
	// 同源判断交给 remotesync：它只放行 /uploads/* 与 /api/file/*。
	_, err := e.CLI.SameOriginAssetURL(raw)
	return err == nil
}
