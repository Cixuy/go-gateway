package config

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// 回归用例：默认值必须落到切片元素上。
// 以前 validate 按值遍历 routes/backends，默认值写进副本就丢了：
// 没配 breaker 的路由阈值 0、窗口 0 秒，熔断每拍都秒过半开，等于永不拦截；
// 没配 weight 的后端权重全是 0，PickBackend 里 total<=0 直接退化到第一个后端。
func TestValidateDefaultsReachSliceElements(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gw.yaml")
	yaml := `listen: ":9000"
auth:
  enabled: false
routes:
  - prefix: "/a"
    backends:
      - url: "http://127.0.0.1:1"
      - url: "http://127.0.0.1:2"
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("写临时配置失败: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	r := cfg.Routes[0]
	if r.Breaker.FailureThreshold != 5 {
		t.Errorf("breaker.failure_threshold 默认值未生效: 得到 %d，期望 5", r.Breaker.FailureThreshold)
	}
	if r.Breaker.OpenSeconds != 10 {
		t.Errorf("breaker.open_seconds 默认值未生效: 得到 %d，期望 10", r.Breaker.OpenSeconds)
	}
	for i, b := range r.Backends {
		if b.Weight != 1 {
			t.Errorf("第 %d 个后端 weight 默认值未生效: 得到 %d，期望 1", i+1, b.Weight)
		}
	}
}

// 显式配置必须原样保留，不能被默认值覆盖。
func TestValidateKeepsExplicitValues(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gw.yaml")
	yaml := `listen: ":9000"
auth:
  enabled: false
routes:
  - prefix: "/b"
    backends:
      - url: "http://127.0.0.1:1"
        weight: 7
    breaker:
      failure_threshold: 2
      open_seconds: 30
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("写临时配置失败: %v", err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	r := cfg.Routes[0]
	if r.Breaker.FailureThreshold != 2 || r.Breaker.OpenSeconds != 30 {
		t.Errorf("显式 breaker 被覆盖: 得到 %d/%d，期望 2/30", r.Breaker.FailureThreshold, r.Breaker.OpenSeconds)
	}
	if r.Backends[0].Weight != 7 {
		t.Errorf("显式 weight 被覆盖: 得到 %d，期望 7", r.Backends[0].Weight)
	}
}

// 回归用例：同一份坏配置只应报一次警。
// 以前热加载失败不更新 modTime，于是每个 tick 都判"文件又变了"，
// 一条写错的配置每 2 秒刷一行日志，把真正的日志淹掉。
func TestWatchReportsBadConfigOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gw.yaml")
	good := `listen: ":9000"
routes:
  - prefix: "/ok"
    backends:
      - url: "http://127.0.0.1:1"
`
	if err := os.WriteFile(path, []byte(good), 0o600); err != nil {
		t.Fatalf("写临时配置失败: %v", err)
	}
	m, err := NewManager(path)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	// 启动后有人把配置改坏了（routes 为空，校验必失败）。
	// 显式写死一个"将来"的 mtime：否则两次写可能落在同一毫秒，
	// 文件系统时间戳分辨率会让这个用例时通时不通。
	badAt := time.Now().Add(time.Hour)
	if err := os.WriteFile(path, []byte("listen: \":9000\"\nroutes: []\n"), 0o600); err != nil {
		t.Fatalf("改坏配置失败: %v", err)
	}
	if err := os.Chtimes(path, badAt, badAt); err != nil {
		t.Fatalf("改时间戳失败: %v", err)
	}

	var reloads atomic.Int32
	m.Watch(10*time.Millisecond, func(*Config) { reloads.Add(1) })
	time.Sleep(300 * time.Millisecond) // 约 30 个 tick

	if got := m.Get().Routes[0].Prefix; got != "/ok" {
		t.Errorf("坏配置不应顶掉旧配置: 得到 %q", got)
	}
	if got := reloads.Load(); got != 0 {
		t.Errorf("坏配置不应触发 onReload: 得到 %d", got)
	}
	// 关键断言：告警次数。改前每 tick 都判"文件又变了"，30 个 tick 就是 30 行告警。
	// 用这个才能抓到"刷屏"，光看配置有没有被覆盖是抓不到的。
	if n := m.WarnCount(); n != 1 {
		t.Errorf("同一份坏配置应只报 1 次警: 得到 %d 次", n)
	}
}
