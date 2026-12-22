package traffic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestFill(t *testing.T) {
	var got atomic.Int64
	refuse := atomic.Bool{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse.Load() {
			http.Error(w, "", http.StatusTooManyRequests)
			return
		}
		if r.URL.Path == "/__up" {
			n, _ := io.Copy(io.Discard, r.Body)
			got.Add(n)
			return
		}
		n, _ := strconv.Atoi(r.FormValue("bytes"))
		_, _ = io.CopyN(w, zeros{}, int64(n))
	}))
	defer s.Close()
	for _, up := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		var moved atomic.Int64
		err := fill(ctx, s.URL, up, 1<<40, &moved, nil, streams, nil)
		cancel()
		if err != nil || moved.Load() == 0 || up && got.Load() == 0 {
			t.Errorf("up=%v: moved %d, %v", up, moved.Load(), err)
		}
	}
	// The limit: a bit more is on its way already, but not much.
	for _, up := range []bool{false, true} {
		var moved atomic.Int64
		const most = 40_000_000
		if err := fill(t.Context(), s.URL, up, most, &moved, nil, streams, nil); err != nil || moved.Load() < most || moved.Load() > most+2_000_000 {
			t.Errorf("limit, up=%v: moved %d, %v", up, moved.Load(), err)
		}
	}
	// Refused: it has to stop by itself, and not ask again and again.
	refuse.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := fill(ctx, s.URL, false, 1<<40, new(atomic.Int64), nil, streams, nil); err == nil || ctx.Err() != nil {
		t.Errorf("refused: %v, %v", err, ctx.Err())
	}
}

// One refused download has to end the measurement. The others would go on, and
// the result would be what's left of the speed.
func TestARefusalEndsTheTest(t *testing.T) {
	var asked atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 2 {
			w.Header().Set("Retry-After", "2575")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		for r.Context().Err() == nil {
			_, _ = w.Write(make([]byte, 1000))
			w.(http.Flusher).Flush()
			time.Sleep(time.Millisecond)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var moved atomic.Int64
	err := fillAll(ctx, server.URL, false, 1<<40, &moved, nil, 3)
	var busy *BusyError
	if !errors.As(err, &busy) {
		t.Fatalf("got %v, want busy", err)
	}
	if left := time.Until(busy.Until); left < 42*time.Minute || left > 43*time.Minute {
		t.Errorf("wait %v, want what the server said", left)
	}
	if ctx.Err() != nil {
		t.Error("the others went on until the end")
	}
}
