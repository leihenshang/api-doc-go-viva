// Package remotesync 是「服务端同步」协议的最小客户端：能力协商、项目列表、
// 增量拉取、全量快照、批量推送。
//
// 契约类型全部来自共享库 `api-doc-go-share/syncapi` —— 服务端与两个客户端用的是同一份
// 结构体，字段不一致在编译期就暴露，不需要各写一套再对拍。
//
// 这里**不含** secret 口令加密与图片资源上传（那是下一档：secrets / UploadAsset），
// 也不含同步引擎（本地文件 ↔ 条目 uid 的映射与冲突处理，见 internal/syncengine）。
package remotesync

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/leihenshang/api-doc-go-share/syncapi"
)

// 协议类型别名：调用方只 import 本包也能拿到全部契约类型。
type (
	Meta     = syncapi.Meta
	State    = syncapi.State
	Item     = syncapi.Item
	Changes  = syncapi.Changes
	Snapshot = syncapi.Snapshot
	Op       = syncapi.Op
	OpResult = syncapi.OpResult
	PushReq  = syncapi.PushReq
	PushResp = syncapi.PushResp
	Payload  = syncapi.Payload
)

// maxSyncBody 是单次响应允许读取的上限：满量快照可能几 MB，但不能无上限。
const maxSyncBody = 64 << 20

// Project 是服务端项目列表里的一项（客户端只需要 id 与名字来选绑定目标）。
//
// 服务端的项目名字段是 `title`（创建请求也是 title）；有些版本/接口会回 `name`，
// 所以两个都解析，由 Projects() 归一化到 Title —— 只认一个的话，真联调时名字会是空的
// （TestClientAgainstDevServer 就是靠这条断言抓出来的）。
type Project struct {
	ID    uint64 `json:"id"`
	Title string `json:"title"`
	Name  string `json:"name,omitempty"`
	// Intro 是项目备注，列表里当副标题用。
	Intro string `json:"intro,omitempty"`
}

// Client 是绑定到某个服务端 + 令牌的同步客户端。零值不可用，用 New 造。
type Client struct {
	BaseURL string
	Token   string
	// Device 是设备标识：服务端用它区分「哪台机器推的」，冲突日志里会显示。
	Device string
	http   *http.Client
}

// New 造一个客户端。baseURL 允许带尾部斜杠，token 为空时请求会被服务端拒绝（401）。
func New(baseURL, token, device string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		Device:  device,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Meta 取服务端能力：版本、协议号、支持的特性。绑定前先调它判断兼容性。
func (c *Client) Meta() (*Meta, error) {
	var out Meta
	err := c.do(http.MethodGet, "/api/meta", nil, &out)
	return &out, err
}

// Projects 拉服务端项目列表（绑定目标从这里选）。只取前 200 个，够用。
func (c *Client) Projects() ([]Project, error) {
	var page struct {
		Items []Project `json:"items"`
	}
	if err := c.do(http.MethodGet, "/api/project?page_num=1&page_size=200", nil, &page); err != nil {
		return nil, err
	}
	for i := range page.Items {
		if page.Items[i].Title == "" {
			page.Items[i].Title = page.Items[i].Name
		}
	}
	return page.Items, nil
}

// State 是廉价探测：当前游标与最老可用游标。比较本地记录的游标就知道要不要拉。
func (c *Client) State(projectID uint64) (*State, error) {
	var out State
	err := c.do(http.MethodGet, fmt.Sprintf("/api/sync/state?project_id=%d", projectID), nil, &out)
	return &out, err
}

// Changes 增量拉取。gap 为真表示 since 早于服务端流水保留窗口，必须改走 Snapshot。
func (c *Client) Changes(projectID uint64, since int64, limit int) (*Changes, error) {
	if limit <= 0 {
		limit = 200
	}
	var out Changes
	err := c.do(http.MethodGet,
		fmt.Sprintf("/api/sync/changes?project_id=%d&since=%d&limit=%d", projectID, since, limit),
		nil, &out)
	return &out, err
}

// Snapshot 全量快照（首次接入或重建本地）。按 offset/limit 分页。
func (c *Client) Snapshot(projectID uint64, offset, limit int) (*Snapshot, error) {
	if limit <= 0 {
		limit = 200
	}
	var out Snapshot
	err := c.do(http.MethodGet,
		fmt.Sprintf("/api/sync/snapshot?project_id=%d&offset=%d&limit=%d", projectID, offset, limit),
		nil, &out)
	return &out, err
}

// Push 批量提交本地变更。服务端逐条返回 ok / conflict / rejected，调用方要逐条处理，
// 不能只看 HTTP 200 就认为成功。
func (c *Client) Push(req *PushReq) (*PushResp, error) {
	if req.DeviceID == "" {
		req.DeviceID = c.Device
	}
	var out PushResp
	err := c.do(http.MethodPost, "/api/sync/push", req, &out)
	return &out, err
}

// maxAssetBytes 单张文档图片的下载上限（与服务端上传上限同量级）。
const maxAssetBytes = 32 << 20

// UploadAsset 上传一张文档图片（multipart POST /api/file/upload），返回服务端 URL 与 sha256。
// 服务端会再校验扩展名、文件头与大小上限，并按内容寻址登记。
func (c *Client) UploadAsset(data []byte, filename string) (string, string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		return "", "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", "", err
	}
	if err := mw.Close(); err != nil {
		return "", "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.BaseURL+"/api/file/upload", &buf)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("上传图片失败：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSyncBody))
	if err != nil {
		return "", "", err
	}
	var wrap struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			URL  string `json:"url"`
			Hash string `json:"hash"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return "", "", fmt.Errorf("上传响应解析失败：%.200s", raw)
	}
	if wrap.Code != 200 || wrap.Data.URL == "" {
		return "", "", fmt.Errorf("服务端拒绝上传图片：%s", wrap.Msg)
	}
	return wrap.Data.URL, wrap.Data.Hash, nil
}

// FetchAsset 拉服务端**同源**的文档图片（/uploads/* 或 /api/file/<hash>）。
// 外链一律拒绝：既不把令牌发给第三方域名，也不做 SSRF。
func (c *Client) FetchAsset(rawURL string) ([]byte, error) {
	full, err := c.sameOriginAssetURL(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodGet, full, nil)
	if err != nil {
		return nil, err
	}
	// /uploads 是公开路由，/api/file 需要令牌；同源时统一带上不增加暴露面。
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载图片失败：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载图片失败：HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAssetBytes))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("图片内容为空")
	}
	return data, nil
}

// sameOriginAssetURL 把相对地址补全为服务端地址；绝对地址必须同源，
// 且路径只能是 /uploads/* 或 /api/file/*（文档图片仅有的两种合法形态）。
func (c *Client) SameOriginAssetURL(raw string) (string, error) { return c.sameOriginAssetURL(raw) }

func (c *Client) sameOriginAssetURL(raw string) (string, error) {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", fmt.Errorf("服务端地址无效：%w", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("图片地址无效：%w", err)
	}
	full := u
	if u.IsAbs() {
		if !strings.EqualFold(u.Host, base.Host) {
			return "", errors.New("不是同步服务端同源地址")
		}
	} else {
		if !strings.HasPrefix(raw, "/") {
			return "", errors.New("图片地址必须是站内绝对路径")
		}
		full = base.ResolveReference(u)
	}
	switch {
	case strings.HasPrefix(full.Path, "/uploads/"), strings.HasPrefix(full.Path, "/api/file/"):
		return full.String(), nil
	default:
		return "", fmt.Errorf("不支持的图片地址：%s", full.Path)
	}
}

// do 发一次请求并解开 {code,msg,data} 包装：服务端所有接口都是这个信封。
func (c *Client) do(method, path string, body any, out any) error {
	if c.BaseURL == "" {
		return fmt.Errorf("同步：服务端地址为空")
	}
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("同步请求失败：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxSyncBody))
	if err != nil {
		return fmt.Errorf("读响应失败：%w", err)
	}
	var wrap struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrap); err != nil {
		return fmt.Errorf("响应不是 JSON（HTTP %d）：%.200s", resp.StatusCode, raw)
	}
	if wrap.Code != 200 {
		if wrap.Msg == "" {
			wrap.Msg = http.StatusText(resp.StatusCode)
		}
		return fmt.Errorf("服务端返回 %d：%s", wrap.Code, wrap.Msg)
	}
	if out != nil && len(wrap.Data) > 0 {
		if err := json.Unmarshal(wrap.Data, out); err != nil {
			return fmt.Errorf("解析 data 失败：%w", err)
		}
	}
	return nil
}
