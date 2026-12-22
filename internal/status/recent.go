package status

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	// logYear is how far back the logs on the Connection page go.
	logYear = 365 * 24 * time.Hour
	// logRows is how many a month shows. More than that, and only the sum
	// matters.
	logRows = 50
	// The page asks every second, but new ones are only saved every few.
	logFor = 4 * time.Second
)

// lastRead keeps what was read from the history for a moment.
type lastRead[T any] struct {
	mu   sync.Mutex
	at   time.Time
	list []T
}

// get returns the last year. Don't change the list, others have it too.
func (l *lastRead[T]) get(ctx context.Context, now time.Time, read func(context.Context, time.Time) ([]T, error)) []T {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.at).Abs() < logFor {
		return l.list
	}
	list, err := read(ctx, now.Add(-logYear))
	if err == nil {
		l.list = list
	} else if ctx.Err() == nil {
		slog.Error("read a log for the connection page", "err", err)
	}
	l.at = now // After a failure too, or the log gets a line every second.
	return l.list
}
