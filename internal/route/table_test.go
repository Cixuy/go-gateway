package route

import (
	"testing"

	"github.com/Cixuy/go-gateway/internal/config"
)

// 回归用例：路由前缀必须按路径段匹配。
// 以前 Match 只做 strings.HasPrefix，"/api" 会把 "/apiary"、"/api-v2" 也吃掉，
// 没配这条路由的请求被静默转发到另一套后端，且日志/指标都挂着 /api 标签。
func TestMatchRespectsPathSegmentBoundary(t *testing.T) {
	routes := []config.RouteConfig{
		{Prefix: "/api"},
		{Prefix: "/api/admin"},
		{Prefix: "/public/"},
		{Prefix: "/"},
	}
	cases := []struct {
		path string
		want string
	}{
		{"/api", "/api"},
		{"/api/x", "/api"},
		{"/api/", "/api"},
		{"/apiary", "/"},          // 不是 /api 的请求
		{"/api-v2/x", "/"},        // 连字符也不算段边界
		{"/api/admin/users", "/api/admin"},
		{"/api/administrator", "/api"},
		{"/public/a.css", "/public/"},
		{"/publicity", "/"},
		{"/other", "/"},
	}
	for _, c := range cases {
		got := Match(routes, c.path)
		if got == nil {
			t.Errorf("%s: 期望命中 %s，实际 nil", c.path, c.want)
			continue
		}
		if got.Prefix != c.want {
			t.Errorf("%s: 期望命中 %s，实际命中 %s", c.path, c.want, got.Prefix)
		}
	}
}

// "/" 是不带尾斜杠的兜底前缀，必须能匹配一切路径
func TestMatchRootFallback(t *testing.T) {
	routes := []config.RouteConfig{{Prefix: "/saas"}}
	if got := Match(routes, "/nothing"); got != nil {
		t.Errorf("/nothing 不应命中 /saas（实际 %s）", got.Prefix)
	}
}
