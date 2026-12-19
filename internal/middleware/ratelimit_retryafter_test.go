package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// Retry-After 要按 rps 算真实等待秒数。以前写死 "1"，rps=0.5 时客户端
// 1 秒后重试仍是 429，白等一轮。
func TestRetryAfterSecByRate(t *testing.T) {
	cases := []struct {
		name string
		rps  float64
		burst int
		want int
	}{
		{"慢速 0.5 rps 攒一个令牌要 2 秒", 0.5, 1, 2},
		{"中速 0.8 rps 向上取整 2 秒", 0.8, 1, 2},
		{"1 rps 至少 1 秒", 1, 1, 1},
		{"快速 10 rps 至少 1 秒", 10, 1, 1},
		{"rps 非正兜底 1 秒", 0, 1, 1},
	}
	for _, c := range cases {
		lim := rate.NewLimiter(rate.Limit(c.rps), c.burst)
		if !lim.Allow() { // 先把初始令牌用掉，模拟桶空
			t.Fatalf("%s: 初始令牌应可用", c.name)
		}
		// 用小 rps 时补充量可忽略；burst=1 下 Tokens()≈0，need≈1
		if got := retryAfterSec(c.rps, lim); got != c.want {
			t.Errorf("%s: 得到 %d 秒，期望 %d 秒", c.name, got, c.want)
		}
	}
}

// 端到端：令牌用尽后 429 的 Retry-After 头随 rps 变化，不再是写死的 1。
func TestRetryAfterHeaderReflectsRate(t *testing.T) {
	rl := NewRateLimiter(0.5, 1)
	h := rl.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	req := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/x", nil)
		r.RemoteAddr = "10.9.9.9:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := req(); w.Code != http.StatusOK {
		t.Fatalf("首个请求应放行，实得 %d", w.Code)
	}
	time.Sleep(2 * time.Millisecond) // 模拟两次请求间隔
	w := req()
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("第二个请求应 429，实得 %d", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After 应为 2（rps=0.5），实得 %q", got)
	}
}
