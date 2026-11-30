package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func reqIP(header string) string {
	r := httptest.NewRequest("GET", "/x", nil)
	r.RemoteAddr = "10.1.2.3:1234"
	if header != "" {
		r.Header.Set("X-Forwarded-For", header)
	}
	return ClientIP(r)
}

// 默认不信任 X-Forwarded-For：客户端随便写个头就能换桶，限流直接失效。
func TestClientIPIgnoresForwardedForByDefault(t *testing.T) {
	TrustProxy = false
	defer func() { TrustProxy = false }()
	if got := reqIP("203.0.113.9"); got != "10.1.2.3" {
		t.Fatalf("未开 trust_proxy 时应取 TCP 对端，得到 %q", got)
	}
}

// 开了 trust_proxy 才处理，且脏值（空元素、非 IP）不能当成 key。
func TestClientIPForwardedForWhenTrusted(t *testing.T) {
	TrustProxy = true
	defer func() { TrustProxy = false }()
	cases := map[string]string{
		"203.0.113.9":           "203.0.113.9",
		"203.0.113.9, 10.0.0.1": "203.0.113.9",
		" , 203.0.113.9":        "203.0.113.9",
		"":                      "10.1.2.3",
	}
	for in, want := range cases {
		if got := reqIP(in); got != want {
			t.Errorf("X-Forwarded-For=%q 期望 %q，得到 %q", in, want, got)
		}
	}
}

func TestRateLimitNotBypassedBySpoofedHeader(t *testing.T) {
	TrustProxy = false
	defer func() { TrustProxy = false }()
	rl := NewRateLimiter(1, 1)
	h := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	code := func(spoof string) int {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "10.1.2.3:1234"
		r.Header.Set("X-Forwarded-For", spoof)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := code("1.1.1.1"); c != http.StatusOK {
		t.Fatalf("首个请求应放行，实得 %d", c)
	}
	if c := code("2.2.2.2"); c != http.StatusTooManyRequests {
		t.Fatalf("伪造新 IP 不应换到新桶，期望 429，实得 %d", c)
	}
}
