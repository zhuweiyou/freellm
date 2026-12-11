package app

import (
	"context"
	"net/http"
	"testing"
)

func TestModelCacheFetchesOnce(t *testing.T) {
	calls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
	})
	ctx := context.Background()
	cache := newModelCache()

	first := cache.rows("opencode", handler, "key", ctx)
	second := cache.rows("opencode", handler, "key", ctx)

	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("unexpected rows: first=%d second=%d", len(first), len(second))
	}
	if calls != 1 {
		t.Errorf("upstream called %d times, want 1 (should be cached)", calls)
	}
}

func TestModelCacheDoesNotCacheEmpty(t *testing.T) {
	calls := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	})
	ctx := context.Background()
	cache := newModelCache()

	if rows := cache.rows("kilo", handler, "key", ctx); len(rows) != 0 {
		t.Fatalf("first call should be empty on failure, got %d", len(rows))
	}
	if rows := cache.rows("kilo", handler, "key", ctx); len(rows) != 1 {
		t.Fatalf("second call should fetch and return 1 row, got %d", len(rows))
	}
	// Third call served from cache.
	if rows := cache.rows("kilo", handler, "key", ctx); len(rows) != 1 {
		t.Fatalf("third call should be cached, got %d", len(rows))
	}
	if calls != 2 {
		t.Errorf("upstream called %d times, want 2", calls)
	}
}

func TestModelCacheIsPerInstance(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
	})
	ctx := context.Background()
	a := newModelCache()
	b := newModelCache()
	if len(a.rows("opencode", handler, "key", ctx)) != 1 {
		t.Fatal("cache a should have data")
	}
	if len(b.byChan) != 0 {
		t.Fatal("cache b must not share state with cache a")
	}
}
