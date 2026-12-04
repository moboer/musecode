// Package contract implements the M05 skeleton: unified response envelope
// and an error-code registry whose messages are rendered per locale
// (AD-07: zh-CN + en-US). Internal errors never leak stack/SQL to clients.
package contract

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// MaxBodyBytes caps JSON request bodies decoded via DecodeJSON.
const MaxBodyBytes = 1 << 20

// DecodeJSON decodes one JSON request body with a hard size cap. It is
// the single body-decoding helper for all modules (m01/m02 previously
// each carried a copy, one of them unbounded).
func DecodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(io.LimitReader(r.Body, MaxBodyBytes)).Decode(v)
}

type Envelope struct {
	Code          int    `json:"code"`
	Data          any    `json:"data"`
	Target        string `json:"target,omitempty"`
	Reason        string `json:"reason,omitempty"`
	NextAction    string `json:"next_action,omitempty"`
	HelpArticleID string `json:"help_article_id,omitempty"`
}

type AppError struct {
	Code       int
	Target     string
	Params     map[string]any
	NextAction string
	HelpID     string
}

func (e *AppError) Error() string { return fmt.Sprintf("app error %d target=%s", e.Code, e.Target) }

// Error-code registry: code -> locale -> message template ({name} params).
var messages = map[int]map[string]string{
	0:    {"zh-CN": "成功", "en-US": "ok"},
	1001: {"zh-CN": "用户名或密码不正确", "en-US": "invalid username or password"},
	1002: {"zh-CN": "无权执行该操作", "en-US": "permission denied"},
	1003: {"zh-CN": "资源不存在", "en-US": "not found"},
	1004: {"zh-CN": "账号已被锁定，请稍后再试", "en-US": "account locked, try later"},
	1005: {"zh-CN": "插件存在已启用的下游依赖：{affected}", "en-US": "plugin has enabled dependents: {affected}"},
	1006: {"zh-CN": "请求参数不合法", "en-US": "invalid request"},
	1500: {"zh-CN": "系统内部错误", "en-US": "internal error"},
}

func Render(code int, locale string, params map[string]any) string {
	m, ok := messages[code]
	if !ok {
		return fmt.Sprintf("error %d", code)
	}
	tpl, ok := m[locale]
	if !ok {
		tpl = m["zh-CN"]
	}
	for k, v := range params {
		tpl = strings.ReplaceAll(tpl, "{"+k+"}", fmt.Sprint(v))
	}
	return tpl
}

func Locale(r *http.Request) string {
	if l := r.Header.Get("X-Locale"); l != "" {
		return l
	}
	if strings.HasPrefix(r.Header.Get("Accept-Language"), "en") {
		return "en-US"
	}
	return "zh-CN"
}

func WriteOK(w http.ResponseWriter, data any) {
	write(w, http.StatusOK, Envelope{Code: 0, Data: data})
}

func WriteError(w http.ResponseWriter, r *http.Request, status int, e *AppError) {
	env := Envelope{
		Code: e.Code, Data: nil, Target: e.Target,
		Reason:     Render(e.Code, Locale(r), e.Params),
		NextAction: e.NextAction, HelpArticleID: e.HelpID,
	}
	write(w, status, env)
}

// WriteInternal hides all internal detail behind code 1500.
func WriteInternal(w http.ResponseWriter, r *http.Request) {
	WriteError(w, r, http.StatusInternalServerError, &AppError{Code: 1500, NextAction: "retry later"})
}

func write(w http.ResponseWriter, status int, env Envelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(env)
}
