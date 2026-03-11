// Package cron implements a heartbeat channel that fires a synthetic InboundMessage
// on a fixed interval. It enables fully autonomous, headless agent operation:
// the agent wakes on each tick, checks its goal state, and continues work.
package cron

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"offdev/micro-agent-go/internal/channel"
)

const (
	channelID   = "cron"
	sessionID   = "cron"
	inboundBuf  = 1
	defaultTick = time.Minute
)

// Channel fires a synthetic InboundMessage at a fixed interval.
//
// Concurrent ticks are suppressed: if the previous tick's handler is still running
// when the next tick fires, the new tick is dropped rather than spawning a second handler.
//
// Tick state is persisted in SQLite (table cron_ticks) so completed ticks are not
// re-fired after a process restart.
type Channel struct {
	content  string
	interval time.Duration
	db       *sql.DB
	msgs     chan *channel.InboundMessage
	mu       sync.Mutex // guards busy; held only while reading/writing the flag
	busy     bool
	stop     chan struct{}
	stopped  chan struct{} // closed by run() on exit
}

// New creates a Cron channel backed by the SQLite database at dbPath.
// content is emitted as InboundMessage.Content on each tick.
// interval <= 0 defaults to 1 minute.
func New(dbPath, content string, interval time.Duration) (*Channel, error) {
	if interval <= 0 {
		interval = defaultTick
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("cron: open db: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := applySchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	c := &Channel{
		content:  content,
		interval: interval,
		db:       db,
		msgs:     make(chan *channel.InboundMessage, inboundBuf),
		stop:     make(chan struct{}),
		stopped:  make(chan struct{}),
	}
	go c.run()
	return c, nil
}

// ID returns the fixed channel identifier.
func (c *Channel) ID() string { return channelID }

// Receive blocks until a tick fires or ctx is cancelled.
func (c *Channel) Receive(ctx context.Context) (*channel.InboundMessage, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case msg, ok := <-c.msgs:
		if !ok {
			return nil, context.Canceled
		}
		return msg, nil
	}
}

// Send is a no-op; the cron channel has no human recipient.
func (c *Channel) Send(_ context.Context, _ *channel.OutboundMessage) error { return nil }

// Stream drains chunks and discards them; the cron channel has no output surface.
func (c *Channel) Stream(_ context.Context, chunks <-chan string) error {
	for range chunks {
	}
	return nil
}

// Close stops the ticker goroutine, waits for it to exit, and releases all resources.
func (c *Channel) Close() error {
	close(c.stop)
	<-c.stopped   // wait for run() to exit before closing msgs and db
	close(c.msgs)
	return c.db.Close()
}

// run is the ticker goroutine. It exits when stop is closed.
func (c *Channel) run() {
	defer close(c.stopped)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-c.stop:
			return
		case t := <-ticker.C:
			c.handleTick(t)
		}
	}
}

// handleTick processes a single ticker event.
// It is a no-op when the previous handler is still running or when the tick has
// already been recorded in SQLite (prevents re-execution after a restart).
func (c *Channel) handleTick(t time.Time) {
	// Single-flight guard: drop tick if previous handler goroutine is still running.
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return
	}
	c.busy = true
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()

	// Truncate to interval boundary for stable deduplication across restarts.
	tickTime := t.Truncate(c.interval).Unix()

	last, err := c.loadLastTick()
	if err != nil || last >= tickTime {
		return // already executed or DB error; skip
	}

	if err := c.saveLastTick(tickTime); err != nil {
		return
	}

	select {
	case c.msgs <- &channel.InboundMessage{SessionID: sessionID, Content: c.content}:
	default:
		// Buffer full: previous tick's message not yet consumed.
		// Drop this tick; the next tick will be attempted.
	}
}

func (c *Channel) loadLastTick() (int64, error) {
	const q = `SELECT last_tick FROM cron_ticks WHERE schedule = ? LIMIT 1`
	var last int64
	if err := c.db.QueryRow(q, channelID).Scan(&last); err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	return last, nil
}

func (c *Channel) saveLastTick(ts int64) error {
	const q = `INSERT INTO cron_ticks (schedule, last_tick) VALUES (?, ?)
ON CONFLICT(schedule) DO UPDATE SET last_tick = excluded.last_tick`
	_, err := c.db.Exec(q, channelID, ts)
	return err
}

func applySchema(db *sql.DB) error {
	const schema = `
CREATE TABLE IF NOT EXISTS cron_ticks (
    schedule  TEXT    PRIMARY KEY,
    last_tick INTEGER NOT NULL DEFAULT 0
);`
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("cron: apply schema: %w", err)
	}
	return nil
}
