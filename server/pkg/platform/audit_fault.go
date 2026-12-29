package platform

import (
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	p "github.com/Awuqing/YiSurKit/server/pkg/protocol"
)

// 仅在 recover 所在协程采集函数名与行号，禁止包含 panic 值、参数和源文件路径。
func (w *statusWriter) recordFault() {
	var pcs [24]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for len(w.fault) < 12 {
		frame, more := frames.Next()
		name, _, _ := strings.Cut(frame.Function, "[")
		name = name[strings.LastIndexByte(name, '/')+1:]
		if frame.Line > 0 && faultFunction.MatchString(name) {
			w.fault = append(w.fault, name+":"+strconv.Itoa(frame.Line))
		}
		if !more {
			break
		}
	}
}

var faultFunction = regexp.MustCompile(`^[A-Za-z0-9_.*()-]{1,150}$`)

// 只处理受支持的分页数值，始终忽略其余查询、正文、头和 cookie。
func auditPaging(raw string) string {
	if raw == "" || len(raw) > 4096 {
		return ""
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	var paging []string
	for _, key := range []string{"limit", "offset"} {
		if len(q[key]) != 1 {
			continue
		}
		if n, err := strconv.ParseUint(q.Get(key), 10, 24); err == nil {
			paging = append(paging, key+"="+strconv.FormatUint(n, 10))
		}
	}
	return strings.Join(paging, "&")
}

func auditReason(v p.AuditEvent, code string) string {
	if v.Kind == "login" && v.Status >= 400 && v.Status < 500 {
		switch code {
		case "otp_required", "factor_unavailable", "password_reset_required", "rate_limit":
			return code
		}
		if v.Status == 401 {
			return "credentials"
		}
	}
	return v.Reason
}
