package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

type smokeConfig struct {
	base                      *url.URL
	username, password, area  string
	report, attachment        string
	metadataOnly, checkReview bool
}

// loadSmokeConfig 校验发布探针的固定目标及所需的专用账号和合成报告标识。
// 参数 无，使用 GRADE_SMOKE_ 前缀的环境配置。
// 返回值 已验证的探针设置，错误中只包含字段名。
func loadSmokeConfig() (smokeConfig, error) {
	cfg := smokeConfig{
		username: os.Getenv("GRADE_SMOKE_USERNAME"), password: os.Getenv("GRADE_SMOKE_PASSWORD"),
		area: os.Getenv("GRADE_SMOKE_AREA_CODE"), report: os.Getenv("GRADE_SMOKE_REPORT_ID"),
		attachment: os.Getenv("GRADE_SMOKE_ATTACHMENT_ID"),
	}
	var err error
	cfg.metadataOnly, err = strconv.ParseBool(env("GRADE_SMOKE_METADATA_ONLY", "false"))
	if err != nil {
		return smokeConfig{}, errors.New("GRADE_SMOKE_METADATA_ONLY 必须是布尔值")
	}
	cfg.checkReview, err = strconv.ParseBool(env("GRADE_SMOKE_CHECK_REVIEW", "true"))
	if err != nil || (!cfg.metadataOnly && !cfg.checkReview) {
		return smokeConfig{}, errors.New("GRADE_SMOKE_CHECK_REVIEW 仅可在隔离演练中关闭")
	}
	cfg.base, err = smokeOrigin(os.Getenv("GRADE_SMOKE_BASE_URL"), cfg.metadataOnly)
	if err != nil {
		return smokeConfig{}, err
	}
	if cfg.username == "" || cfg.password == "" || len(cfg.username) > 128 || len(cfg.password) > 1024 {
		return smokeConfig{}, errors.New("请配置有效的 GRADE_SMOKE_USERNAME 和 GRADE_SMOKE_PASSWORD")
	}
	if !smokeUUID(cfg.report) {
		return smokeConfig{}, errors.New("GRADE_SMOKE_REPORT_ID 必须是报告 UUID")
	}
	if (!cfg.metadataOnly || cfg.attachment != "") && !smokeUUID(cfg.attachment) {
		return smokeConfig{}, errors.New("GRADE_SMOKE_ATTACHMENT_ID 必须是附件 UUID")
	}
	return cfg, nil
}

// smokeOrigin 限定发布探针只向明确的 HTTPS 或隔离回环源站发送登录凭据。
// 参数 target 为源站地址，metadataOnly 表示在隔离数据库上演练读取。
// 返回值 无额外路径参数的源站地址，或不含地址内容的错误。
func smokeOrigin(target string, metadataOnly bool) (*url.URL, error) {
	base, err := url.Parse(target)
	if err != nil || base.Hostname() == "" || base.User != nil || base.Fragment != "" || base.ForceQuery ||
		base.RawQuery != "" || base.RawPath != "" || (base.Path != "" && base.Path != "/") {
		return nil, errors.New("GRADE_SMOKE_BASE_URL 必须是没有路径、凭据和参数的源站地址")
	}
	local := net.ParseIP(base.Hostname()).IsLoopback()
	if metadataOnly && (base.Scheme != "http" || !local) || !metadataOnly && base.Scheme != "https" {
		return nil, errors.New("公网探针需要 HTTPS，隔离演练需要回环 HTTP")
	}
	return base, nil
}

// smokeUUID 校验自动验收配置中的报告及附件路径标识。
// 参数 value 为测试夹具的 UUID。
// 返回值 标识是否为规范的小写 UUID。
func smokeUUID(value string) bool {
	var id pgtype.UUID
	return len(value) == 36 && id.Scan(value) == nil && id.Valid && id.String() == value
}

type smokeProbe struct {
	base   *url.URL
	client http.Client
}

// runSmoke 通过指定站点验证登录、报告和原件，再注销本次会话。
// 参数 ctx 控制整体时间，cfg 为已验证配置，client 为建立连接所用客户端。
// 返回值 当前失败的验证阶段，错误中不包含响应正文或凭据。
func runSmoke(ctx context.Context, cfg smokeConfig, client *http.Client) (err error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return errors.New("无法建立发布探针会话")
	}
	probe := smokeProbe{base: cfg.base, client: *client}
	probe.client.Jar = jar
	probe.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if err := probe.page(ctx, "登录页", "/login", `<html`); err != nil {
		return err
	}
	if err := probe.login(ctx, cfg); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		_, _, logoutErr := probe.request(cleanup, "注销探针会话", http.MethodPost,
			"/api/v1/auth/logout", http.StatusNoContent, nil, false)
		if err == nil {
			err = logoutErr
		}
	}()
	if err := probe.checkSession(ctx, cfg.area); err != nil {
		return err
	}
	if err := probe.report(ctx, cfg); err != nil {
		return err
	}
	if cfg.checkReview {
		return probe.page(ctx, "审核工作台", "/review/", `data-page="platform-review"`)
	}
	return nil
}

// login 通过正式登录接口发放专用探针账号的会话 Cookie。
// 参数 ctx 控制请求期限，cfg 为探针账号及可选登录辖区。
// 返回值 登录或会话校验错误。
func (p smokeProbe) login(ctx context.Context, cfg smokeConfig) error {
	credentials, err := json.Marshal(map[string]string{
		"username": cfg.username, "password": cfg.password, "areaCode": cfg.area,
	})
	if err != nil {
		return errors.New("无法编码发布探针登录参数")
	}
	_, _, err = p.request(ctx, "登录", http.MethodPost, "/api/v1/auth/login", http.StatusOK, credentials, false)
	return err
}

// checkSession 使用已发放的 Cookie 校验权限范围及首登状态。
// 参数 ctx 控制请求期限，area 为监管账号应绑定的辖区，系统管理员使用空值。
// 返回值 会话身份或配置不一致时的错误。
func (p smokeProbe) checkSession(ctx context.Context, area string) error {
	var session struct {
		Role       string `json:"roleCode"`
		Area       string `json:"areaCode"`
		MustChange *bool  `json:"mustChangePassword"`
	}
	if err := p.readJSON(ctx, "登录会话", "/api/v1/auth/session", &session); err != nil {
		return err
	}
	if session.MustChange == nil || *session.MustChange ||
		(area != "" && (session.Role != "ROLE_REGULATOR" || session.Area != area)) ||
		(area == "" && session.Role != "ROLE_SYS_ADMIN") {
		return errors.New("探针账号角色、辖区或首登状态不符合配置")
	}
	return nil
}

// report 核对已授权报告、附件列表及确切原件的一个字节。
// 参数 ctx 控制请求期限，cfg 为合成报告及附件标识和隔离模式。
// 返回值 探针目标不可用、内容不正确或无法分片读取的错误。
func (p smokeProbe) report(ctx context.Context, cfg smokeConfig) error {
	path := "/api/v1/reports/" + cfg.report
	var detail struct{ ID string }
	if err := p.readJSON(ctx, "报告详情", path, &detail); err != nil {
		return err
	}
	if detail.ID != cfg.report {
		return errors.New("报告详情未返回配置的报告")
	}
	var attachments struct {
		Items []struct {
			ID, Kind string
			Size     int64
		}
	}
	if err := p.readJSON(ctx, "报告附件列表", path+"/attachments", &attachments); err != nil {
		return err
	}
	for _, file := range attachments.Items {
		if file.Kind != "report_file" || file.Size <= 0 || (cfg.attachment != "" && file.ID != cfg.attachment) {
			continue
		}
		if cfg.metadataOnly {
			return nil
		}
		return p.originalByte(ctx, path+"/attachments/"+file.ID, file.Size)
	}
	return errors.New("报告附件列表未返回有效的正文附件")
}

// originalByte 验证公网代理向已授权请求返回正确的原件字节范围。
// 参数 ctx 控制请求期限，path 为授权下载路径，size 为列表登记的附件大小。
// 返回值 原件下载请求失败或分片协议不匹配的错误。
func (p smokeProbe) originalByte(ctx context.Context, path string, size int64) error {
	body, header, err := p.request(ctx, "报告附件分片", http.MethodGet, path, http.StatusPartialContent, nil, true)
	if err != nil {
		return err
	}
	if len(body) != 1 || header.Get("Content-Range") != fmt.Sprintf("bytes 0-0/%d", size) {
		return errors.New("报告附件分片大小与登记附件不一致")
	}
	return nil
}

// page 核对站点响应确实是目标应用页面。
// 参数 ctx 控制请求期限，stage 为日志阶段，path 和 marker 为页面及内容标识。
// 返回值 页面状态、类型或内容不符时的错误。
func (p smokeProbe) page(ctx context.Context, stage, path, marker string) error {
	body, header, err := p.request(ctx, stage, http.MethodGet, path, http.StatusOK, nil, false)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(header.Get("Content-Type"), "text/html") || !bytes.Contains(body, []byte(marker)) {
		return fmt.Errorf("%s未返回预期页面", stage)
	}
	return nil
}

// readJSON 严格读取指定的已认证接口响应。
// 参数 ctx 控制请求期限，stage 和 path 为阶段及站内地址，result 接收 JSON 结果。
// 返回值 状态码、响应类型或 JSON 解码错误。
func (p smokeProbe) readJSON(ctx context.Context, stage, path string, result any) error {
	body, header, err := p.request(ctx, stage, http.MethodGet, path, http.StatusOK, nil, false)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(header.Get("Content-Type"), "application/json") || json.Unmarshal(body, result) != nil {
		return fmt.Errorf("%s未返回预期 JSON", stage)
	}
	return nil
}

// request 向固定源站请求一个验证目标，并限制返回体大小。
// 参数 ctx 控制请求，stage、method、path、expected 为验证条件，input 是登录正文，firstByte 控制分片请求。
// 返回值 已限制大小的响应内容和响应头，或不含请求地址和正文的错误。
func (p smokeProbe) request(ctx context.Context, stage, method, path string, expected int,
	input []byte, firstByte bool,
) ([]byte, http.Header, error) {
	target := p.base.ResolveReference(&url.URL{Path: path})
	req, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(input))
	if err != nil {
		return nil, nil, fmt.Errorf("%s请求无效", stage)
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", p.base.Scheme+"://"+p.base.Host)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if firstByte {
		req.Header.Set("Range", "bytes=0-0")
	}
	res, err := p.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("%s请求失败，检查连接、TLS 或超时", stage)
	}
	defer res.Body.Close()
	if res.StatusCode != expected {
		return nil, nil, fmt.Errorf("%s返回 HTTP %d，预期为 %d", stage, res.StatusCode, expected)
	}
	limit := int64(2 << 20)
	if firstByte {
		limit = 1
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, nil, fmt.Errorf("%s响应读取失败或内容超限", stage)
	}
	return body, res.Header, nil
}
