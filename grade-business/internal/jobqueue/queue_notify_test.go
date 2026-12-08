package jobqueue

import (
	"context"
	"testing"
	"time"
)

// TestQueueWakeAndLostWakeFallback 用途 验证有信号立即执行，信号丢失时仍然按时轮询。
// 参数 t 为使用受控通知和工人回调的单元测试上下文。
// 返回值 无；处理遗漏或通知延迟接近轮询周期时失败。
func TestQueueWakeAndLostWakeFallback(t *testing.T) {
	for _, trial := range []struct {
		name string
		wake bool
		poll time.Duration
	}{
		{name: "本地提交唤醒", wake: true, poll: time.Second},
		{name: "丢失信号仍轮询", poll: 30 * time.Millisecond},
	} {
		t.Run(trial.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			defer func() { cancel(); <-done }()
			wake := make(chan struct{}, 1)
			processed := make(chan time.Time, 2)
			go func() {
				defer close(done)
				RunNotified(ctx, 1, trial.poll, wake, func(context.Context) error {
					select {
					case processed <- time.Now():
					default:
					}
					return nil
				}, func(err error) { t.Error(err) })
			}()
			<-processed // 确认首次扫描已发出，接下来只观察唤醒或下一轮定时扫描。
			began := time.Now()
			if trial.wake {
				wake <- struct{}{}
			}
			select {
			case at := <-processed:
				if duration := at.Sub(began); duration >= 200*time.Millisecond {
					t.Fatalf("处理延迟 %s，超过 200ms", duration)
				}
			case <-time.After(200 * time.Millisecond):
				t.Fatal("待处理请求未被唤醒或轮询发现")
			}
		})
	}
}
