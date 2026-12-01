// Package store 提供數據庫連接池與事務封裝，以及數據庫錯誤到平台錯誤的映射。
// 表結構由 service/migrations（Alembic）管理，Go 核心與 Python 核心共用同一個數據庫。
package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/cjw331819353-ux/SemNexus/internal/domain"
)

// Open 創建連接池並驗證連通性。
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}

// InTx 在一個事務中執行 fn：返回錯誤時回滾，否則提交。
// 唯一約束 / 外鍵衝突統一轉成 409，與 Python 核心對 IntegrityError 的處理一致。
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	err := pgx.BeginFunc(ctx, pool, fn)
	return MapError(err)
}

// MapError 把數據庫完整性錯誤轉成 409；其他錯誤原樣返回。
func MapError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "23503", "23502": // unique / foreign key / not null
			return domain.Conflict("%s", pgErr.Message)
		}
	}
	return err
}

// IsNoRows 判斷是否為「查無記錄」。
func IsNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
