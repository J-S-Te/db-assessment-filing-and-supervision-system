package migrations

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var scripts embed.FS

// Apply 按文件编号在事务内应用待执行的业务库迁移。
// 参数 ctx 控制迁移期限，pool 为明确配置的业务库。
// 返回值 迁移、版本记录或数据库错误。
func Apply(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(271123881)`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	files, err := fs.Glob(scripts, "*.sql")
	if err != nil {
		return err
	}
	for _, name := range files {
		var present bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&present); err != nil {
			return err
		}
		if present {
			continue
		}
		script, err := scripts.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(script)); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(name) VALUES($1)`, name); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Verify 核对当前镜像包含的迁移均已登记，允许旧应用运行在兼容的较新结构上。
// 参数 ctx 控制查询期限，pool 为经过独立迁移的数据库。
// 返回值 缺少的迁移记录或数据库错误，全部就绪时为 nil。
func Verify(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := fs.Glob(scripts, "*.sql")
	if err != nil {
		return err
	}
	var missing int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM unnest($1::text[]) wanted(name)
		WHERE NOT EXISTS (SELECT 1 FROM schema_migrations applied WHERE applied.name=wanted.name)`,
		files).Scan(&missing)
	if err != nil {
		return err
	}
	if missing != 0 {
		return fmt.Errorf("业务库缺少 %d 个迁移记录", missing)
	}
	return nil
}
