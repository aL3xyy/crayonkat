package traffic

import (
	"context"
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
		err := fill(ctx, s.URL, up, 1<<40, &moved)
		cancel()
		if err != nil || moved.Load() == 0 || up && got.Load() == 0 {
			t.Errorf("up=%v: moved %d, %v", up, moved.Load(), err)
		}
	}
	// The limit: a bit more is on its way already, but not much.
	for _, up := range []bool{false, true} {
		var moved atomic.Int64
		const most = 40_000_000
		if err := fill(t.Context(), s.URL, up, most, &moved); err != nil || moved.Load() < most || moved.Load() > most+2_000_000 {
			t.Errorf("limit, up=%v: moved %d, %v", up, moved.Load(), err)
		}
	}
	// Refused: it has to stop by itself, and not ask again and again.
	refuse.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := fill(ctx, s.URL, false, 1<<40, new(atomic.Int64)); err == nil || ctx.Err() != nil {
		t.Errorf("refused: %v, %v", err, ctx.Err())
	}
}
