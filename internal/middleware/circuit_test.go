package middleware

import (
	"testing"
	"time"
)

// 熔断打开 → 过期转半开，第一个请求放行；此后若探测请求一直没回来
// （后端 hang 住，Guard 的 next.ServeHTTP 不返回，Success/Failure 都不会被调到），
// 老实现会让 Allow() 永远返回 false：状态卡在 half-open，既不是 open 也不算 closed，
// healthz 的 breakersOpen 也数不到它，只能重启进程才恢复。
func TestBreakerHalfOpenDoesNotStickWhenProbeHangs(t *testing.T) {
	openFor := 20 * time.Millisecond
	b := NewBreaker(1, openFor)

	b.Failure() // 达到阈值 → open
	if b.State() != "open" {
		t.Fatalf("期望 open，实际 %s", b.State())
	}

	time.Sleep(2 * openFor) // 等过 open 窗口
	if !b.Allow() {
		t.Fatal("open 过期后的第一个请求应当放行")
	}
	if b.State() != "half-open" {
		t.Fatalf("期望 half-open，实际 %s", b.State())
	}

	// 探测请求"挂住"，这里既不调 Success 也不调 Failure
	if b.Allow() {
		t.Fatal("探测在飞时不该再放行第二个（会同时打到坏后端）")
	}

	// 超过 2 个 openFor 还没结果，必须重新放行一个探测，否则永久卡死
	time.Sleep(3 * openFor)
	if !b.Allow() {
		t.Fatal("探测挂死后应当再放一个，实际仍被拒 → 熔断永久卡在半开")
	}
}

// 探测成功要能正常回到 closed，不能因为上面加的兜底逻辑而退化成"一直放行"。
func TestBreakerProbeSuccessCloses(t *testing.T) {
	b := NewBreaker(1, 10*time.Millisecond)
	b.Failure()
	time.Sleep(20 * time.Millisecond)

	if !b.Allow() || b.State() != "half-open" {
		t.Fatalf("期望进入 half-open，实际 %s", b.State())
	}
	b.Success()
	if b.State() != "closed" {
		t.Fatalf("探测成功后应回到 closed，实际 %s", b.State())
	}
	if !b.Allow() {
		t.Fatal("closed 状态必须放行")
	}
}
