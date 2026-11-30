package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	if url == "" {
		url = "postgres://servicehub:servicehub@localhost:5432/servicehub?sslmode=disable"
	}

	var lastErr error

	for i := 0; i < 10; i++ {
		pool, err := pgxpool.New(ctx, url)
		if err == nil {
			err = pool.Ping(ctx)
		}

		if err == nil {
			return pool, nil
		}

		lastErr = err

		if pool != nil {
			pool.Close()
		}

		if i == 9 {
			break
		}

		timer := time.NewTimer(time.Second)

		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	return nil, fmt.Errorf("connect to postgres: %w", lastErr)
}

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	sql := `
	CREATE TABLE IF NOT EXISTS users (
		id BIGSERIAL PRIMARY KEY,
		email TEXT UNIQUE NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS plans (
		id BIGSERIAL PRIMARY KEY,
		name TEXT NOT NULL,
		price_cents BIGINT NOT NULL CHECK(price_cents >= 0),
		duration_days INT NOT NULL CHECK(duration_days > 0),
		active BOOLEAN NOT NULL DEFAULT TRUE
	);

	CREATE TABLE IF NOT EXISTS orders (
		id BIGSERIAL PRIMARY KEY,
		user_id BIGINT NOT NULL REFERENCES users(id),
		plan_id BIGINT NOT NULL REFERENCES plans(id),
		status TEXT NOT NULL DEFAULT 'pending'
			CHECK(status IN ('pending', 'paid')),
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS payments (
		id BIGSERIAL PRIMARY KEY,
		order_id BIGINT UNIQUE NOT NULL REFERENCES orders(id),
		status TEXT NOT NULL CHECK(status IN ('succeeded')),
		amount_cents BIGINT NOT NULL CHECK(amount_cents >= 0),
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);

	CREATE TABLE IF NOT EXISTS subscriptions (
		id BIGSERIAL PRIMARY KEY,
		user_id BIGINT NOT NULL REFERENCES users(id),
		plan_id BIGINT NOT NULL REFERENCES plans(id),
		order_id BIGINT UNIQUE NOT NULL REFERENCES orders(id),
		status TEXT NOT NULL DEFAULT 'active'
			CHECK(status IN ('active', 'cancelled')),
		started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		expires_at TIMESTAMPTZ NOT NULL,
		cancelled_at TIMESTAMPTZ
	);

	INSERT INTO plans (name, price_cents, duration_days)
	SELECT 'Basic', 49900, 30
	WHERE NOT EXISTS (
		SELECT 1 FROM plans WHERE name = 'Basic'
	);

	INSERT INTO plans (name, price_cents, duration_days)
	SELECT 'Pro', 99900, 30
	WHERE NOT EXISTS (
		SELECT 1 FROM plans WHERE name = 'Pro'
	);
	`

	_, err := pool.Exec(ctx, sql)
	if err != nil {
		return fmt.Errorf("database migration: %w", err)
	}

	return nil
}
