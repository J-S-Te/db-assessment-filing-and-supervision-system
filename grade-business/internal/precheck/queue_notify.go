package precheck

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const queueNotifyChannel = "filing_precheck_ready"
const queueNotifySQL = `SELECT pg_notify('` + queueNotifyChannel + `',current_schema()||':'||$1::text)`

// notifyQueueOnCommit 用途 在入队事务提交时唤醒其他服务实例。
// 参数 ctx、tx、stage 为持有新入队批次的事务上下文、事务和调度阶段。
// 返回值 事务内登记通知时的数据库错误。
func notifyQueueOnCommit(ctx context.Context, tx pgx.Tx, stage string) error {
	_, err := tx.Exec(ctx, queueNotifySQL, stage)
	return err
}

// watchQueueNotifications 用途 通过专用连接监听瞬时通知，失连后恢复，定时扫表独立继续。
// 参数 ctx 控制服务生命周期，initialDone 让首次扫描发生在尝试订阅之后。
// 返回值 无。
func (s *Service) watchQueueNotifications(ctx context.Context, initialDone chan struct{}) {
	var once sync.Once
	ready := func() { once.Do(func() { close(initialDone) }) }
	defer ready()
	for ctx.Err() == nil {
		s.listenQueueNotifications(ctx, ready)
		retry := time.NewTimer(queuePollInterval)
		select {
		case <-ctx.Done():
			retry.Stop()
			return
		case <-retry.C:
		}
	}
}

// listenQueueNotifications 用途 为一个数据库会话订阅队列事件，归还时清除订阅。
// 参数 ctx 为监听生命周期，ready 在初次订阅尝试结束时通知调度器。
// 返回值 无，数据库断开或服务终止时返回给重连循环。
func (s *Service) listenQueueNotifications(ctx context.Context, ready func()) {
	setup, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := s.pool.Acquire(setup)
	if err != nil {
		ready()
		return
	}
	defer conn.Release()
	var schema string
	if err := conn.QueryRow(setup, `SELECT current_schema()`).Scan(&schema); err != nil {
		ready()
		return
	}
	if _, err := conn.Exec(setup, `LISTEN `+queueNotifyChannel); err != nil {
		ready()
		return
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer done()
		if _, err := conn.Exec(cleanup, `UNLISTEN `+queueNotifyChannel); err != nil {
			_ = conn.Hijack().Close(cleanup)
		}
	}()
	ready()
	// 订阅恢复后再扫一次，补上上个会话断开期间已提交的任务。
	s.notifyReview()
	s.NotifyPreparation()
	prefix := schema + ":"
	for ctx.Err() == nil {
		event, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return
		}
		stage, sameSchema := strings.CutPrefix(event.Payload, prefix)
		if sameSchema && stage == "review" {
			s.notifyReview()
		}
		if sameSchema && stage == "preparation" {
			s.NotifyPreparation()
		}
	}
}
