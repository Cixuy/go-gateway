package middleware

import (
	"net"
	"net/http"
	"strings"
)

// Chain 按顺序组合中间件，最外层先执行。
func Chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// TrustProxy 为 true 时才采信 X-Forwarded-For。
// 默认 false：该头客户端可任意伪造，之前无条件采信等于给所有人一个「换 IP 就换新令牌桶」
// 的后门——连打 N 次换 N 个假 IP，限流形同虚设。
var TrustProxy bool

// ClientIP 从请求里取客户端 IP。
// 只有前置了可信反代（TrustProxy=true）才用 X-Forwarded-For 的原始地址逐跳剥离；
// 否则一律以 TCP 连接对端为准，伪造头无效。
func ClientIP(r *http.Request) string {
	if TrustProxy {
		if ip := forwardedFor(r.Header.Get("X-Forwarded-For")); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// forwardedFor 从头尾两端剥掉空白与空元素，取第一个合法 IP。
// 空串、","、" , 10.0.0.1" 这类脏值不能当成主机名记账（否则所有畸形请求共用一个桶）。
func forwardedFor(v string) string {
	for _, part := range strings.Split(v, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if net.ParseIP(p) != nil || strings.HasPrefix(p, "_") {
			return p
		}
	}
	return ""
}

// StatusWriter 记录响应状态码，供熔断与指标使用。
type StatusWriter struct {
	http.ResponseWriter
	Status int
}

func NewStatusWriter(w http.ResponseWriter) *StatusWriter {
	return &StatusWriter{ResponseWriter: w, Status: http.StatusOK}
}

func (w *StatusWriter) WriteHeader(code int) {
	w.Status = code
	w.ResponseWriter.WriteHeader(code)
}
