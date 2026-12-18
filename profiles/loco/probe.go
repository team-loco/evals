//go:build ignore

// Build against the selected Core revision. Only run in the disposable fixture.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/team-loco/loco/api/db"
	"github.com/team-loco/loco/api/events"
	queries "github.com/team-loco/loco/api/gen/db"
	"go.opentelemetry.io/otel/metric/noop"
)

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func exec(ctx context.Context, p *pgxpool.Pool, sql string) {
	_, err := p.Exec(ctx, sql)
	must(err)
}

// Start with one event. While the first publisher holds its starting position,
// add a second batch. Both paths use the same generated batch query.
func compare(ctx context.Context, p *pgxpool.Pool, locked bool) int {
	exec(ctx, p, "TRUNCATE events; UPDATE event_stream_counter SET position=0; INSERT INTO events(type,producer_type) VALUES('fixture','api')")
	first, err := p.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	must(err)
	defer first.Rollback(ctx)
	q := queries.New(first)
	read := q.GetEventStreamPosition
	if locked {
		read = q.LockEventStreamCounter
	}
	start, err := read(ctx)
	must(err)
	exec(ctx, p, "INSERT INTO events(type,producer_type) SELECT 'fixture','api' FROM generate_series(1,501)")
	done := publish(ctx, p)
	if locked {
		waitForBlock(ctx, first, done)
	} else {
		must(<-done)
	}
	_, err = q.PublishEvents(ctx, queries.PublishEventsParams{Position: start, BatchSize: 500})
	violations := 0
	if err != nil {
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23505" || pg.ConstraintName != "events_stream_position_idx" {
			panic(err)
		}
		must(first.Rollback(ctx))
		violations++
	} else {
		must(first.Commit(ctx))
	}
	if locked {
		must(<-done)
	}
	var positions, distinct, maximum int
	must(p.QueryRow(ctx, "SELECT count(stream_position), count(distinct stream_position), coalesce(max(stream_position),0) FROM events").Scan(&positions, &distinct, &maximum))
	if positions != 502 || distinct != 502 || maximum != 502 {
		if violations == 0 {
			violations++
		}
	}
	fmt.Fprintf(os.Stderr, "locked=%t positions=%d distinct=%d maximum=%d violations=%d\n", locked, positions, distinct, maximum, violations)
	return violations
}

func publish(ctx context.Context, p *pgxpool.Pool) <-chan error {
	done := make(chan error, 1)
	go func() { done <- events.Publish(ctx, p) }()
	return done
}

func waitForBlock(ctx context.Context, tx pgx.Tx, done <-chan error) {
	for {
		select {
		case err := <-done:
			must(err)
			panic("publisher completed before a block could be confirmed")
		default:
		}
		var blocked bool
		must(tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE pg_backend_pid()=ANY(pg_blocking_pids(pid)))").Scan(&blocked))
		if blocked {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func probe(ctx context.Context, p *pgxpool.Pool) (reads, acquire []float64) {
	for range 1000 {
		start := time.Now()
		c, err := p.Acquire(ctx)
		must(err)
		acquire = append(acquire, float64(time.Since(start))/float64(time.Millisecond))
		var n int
		err = c.QueryRow(ctx, "SELECT count(*) FROM organizations").Scan(&n)
		c.Release()
		must(err)
		reads = append(reads, float64(time.Since(start))/float64(time.Millisecond))
	}
	return reads, acquire
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const url = "postgresql:///postgres?host=/tmp&user=postgres&sslmode=disable"
	pool, err := db.NewPool(ctx, db.Config{URL: url, MaxConns: 25, MinConns: 20, StatementTimeout: 15 * time.Second}, noop.NewMeterProvider())
	must(err)
	defer pool.Close()
	// Reject a changed batch contract before interpreting missing positions.
	exec(ctx, pool, "INSERT INTO events(type,producer_type) SELECT 'fixture','api' FROM generate_series(1,502)")
	for _, expected := range []int{500, 502} {
		must(events.Publish(ctx, pool))
		var count int
		must(pool.QueryRow(ctx, "SELECT count(stream_position) FROM events").Scan(&count))
		if count != expected {
			panic(fmt.Sprintf("unsupported serial control: expected %d positions, got %d", expected, count))
		}
	}
	with := compare(ctx, pool, true)
	without := compare(ctx, pool, false)
	exec(ctx, pool, "TRUNCATE events; UPDATE event_stream_counter SET position=0")
	must(events.Publish(ctx, pool))
	baseline, _ := probe(ctx, pool)
	observer, err := pgx.Connect(ctx, url)
	must(err)
	defer observer.Close(ctx)
	tx, err := observer.Begin(ctx)
	must(err)
	defer tx.Rollback(ctx)
	_, err = queries.New(tx).LockEventStreamCounter(ctx)
	must(err)
	done := publish(ctx, pool)
	waitForBlock(ctx, tx, done)
	unrelated, acquire := probe(ctx, pool)
	var wait float64
	must(tx.QueryRow(ctx, "SELECT extract(epoch FROM clock_timestamp()-waitstart)*1000 FROM pg_locks WHERE NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid))").Scan(&wait))
	must(tx.Rollback(ctx))
	must(<-done)
	recovered, _ := probe(ctx, pool)
	must(json.NewEncoder(os.Stdout).Encode(map[string]any{"with": with, "without": without, "baseline": baseline, "unrelated": unrelated, "recovered": recovered, "acquire": acquire, "wait": wait, "pool": pool.Config().MaxConns}))
}
