package route

import (
	"math/rand"
	"strings"

	"github.com/Cixuy/go-gateway/internal/config"
)

// Match 按路径段前缀匹配，返回命中的路由。
// 只做 strings.HasPrefix 的话 "/api" 会把 "/apiary"、"/api-v2" 一并吃掉：
// 明明没配这条路由的请求被转发到别的服务，日志里还挂着 /api 的标签，排查时很难看出来。
// 边界要求 prefix 后面是路径结束或 "/"。
func Match(routes []config.RouteConfig, path string) *config.RouteConfig {
	var best *config.RouteConfig
	for i := range routes {
		r := &routes[i]
		// "/" 是兜底前缀，匹配一切
		if r.Prefix != "/" && !hasSegmentPrefix(path, r.Prefix) {
			continue
		}
		if best == nil || len(r.Prefix) > len(best.Prefix) {
			best = r
		}
	}
	return best
}

// hasSegmentPrefix 判断 path 是否落在 prefix 这个路径段下。
// 末尾带 "/" 的 prefix（如 "/public/"）沿用原有的纯前缀语义。
func hasSegmentPrefix(path, prefix string) bool {
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	if strings.HasSuffix(prefix, "/") || len(path) == len(prefix) {
		return true
	}
	return path[len(prefix)] == '/'
}

// PickBackend 按权重挑一个后端。权重相同的多个实例即轮询的近似实现。
func PickBackend(backends []config.BackendConfig) config.BackendConfig {
	total := 0
	for _, b := range backends {
		total += b.Weight
	}
	if total <= 0 {
		return backends[0]
	}
	n := rand.Intn(total)
	for _, b := range backends {
		n -= b.Weight
		if n < 0 {
			return b
		}
	}
	return backends[0]
}

// RewritePath 把外部路径前缀替换成后端期望的路径。
// 例如 /review/api/x 转发到后端时保留 /api/x。
func RewritePath(prefix, path string) string {
	trimmed := strings.TrimPrefix(path, prefix)
	if trimmed == "" {
		return "/"
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "/" + trimmed
	}
	return trimmed
}
