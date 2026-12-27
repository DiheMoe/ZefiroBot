package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/DiheMoe/ZerinoBot/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
)

type BotStore struct {
	q *query.Queries
}

func NewBotStore(pool *pgxpool.Pool) *BotStore {
	return &BotStore{q: query.New(pool)}
}

func (b *BotStore) Get(ctx context.Context, key string) ([]byte, error) {
	val, err := b.q.BotStoreGet(ctx, key)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, store.ErrNotFound
	case err != nil:
		return nil, fmt.Errorf("读取机器人框架的状态：%w", err)
	}
	return val, nil
}

func (b *BotStore) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if err := b.q.BotStoreSet(ctx, query.BotStoreSetParams{Key: key, Value: nonNil(val), Ttl: lifetime(ttl)}); err != nil {
		return fmt.Errorf("写入机器人框架的状态：%w", err)
	}
	return nil
}

func (b *BotStore) SetNX(ctx context.Context, key string, val []byte, ttl time.Duration) (bool, error) {
	n, err := b.q.BotStoreSetNX(ctx, query.BotStoreSetNXParams{Key: key, Value: nonNil(val), Ttl: lifetime(ttl)})
	if err != nil {
		return false, fmt.Errorf("写入还不存在的机器人框架的状态：%w", err)
	}
	return n == 1, nil
}

// store.Store 的契约里 nil 表示 key 不存在，空的切片是一个值，所以按 nil 分情况，不按长度。
func (b *BotStore) CompareAndSwap(ctx context.Context, key string, oldVal, newVal []byte, ttl time.Duration) (bool, error) {
	switch {
	case oldVal == nil && newVal == nil:
		_, err := b.Get(ctx, key)
		if errors.Is(err, store.ErrNotFound) {
			return true, nil
		}
		return false, err
	case oldVal == nil:
		return b.SetNX(ctx, key, newVal, ttl)
	}
	var n int64
	var err error
	if newVal == nil {
		n, err = b.q.BotStoreDeleteIf(ctx, query.BotStoreDeleteIfParams{Key: key, OldValue: oldVal})
	} else {
		n, err = b.q.BotStoreSwap(ctx, query.BotStoreSwapParams{Key: key, OldValue: oldVal, NewValue: newVal, Ttl: lifetime(ttl)})
	}
	if err != nil {
		return false, fmt.Errorf("比较并替换机器人框架的状态：%w", err)
	}
	return n == 1, nil
}

func (b *BotStore) Delete(ctx context.Context, key string) error {
	if err := b.q.BotStoreDelete(ctx, key); err != nil {
		return fmt.Errorf("删除机器人框架的状态：%w", err)
	}
	return nil
}

// ttl 小于等于 0 时传 NULL，now() 加上 NULL 得到的 expires_at 也是 NULL，表示不过期。
func lifetime(ttl time.Duration) pgtype.Interval {
	if ttl <= 0 {
		return pgtype.Interval{}
	}
	return interval(ttl)
}

var _ store.Store = (*BotStore)(nil)
