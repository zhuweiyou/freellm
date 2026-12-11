package app

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/zhuweiyou/freellm/internal/proxypool"
)

func newHandler(gateway http.Handler, pool *proxypool.Pool, subscriptions int, clientKeys []string, internalKey string) http.Handler {
	router := chi.NewRouter()
	router.Get("/freellm/health", func(w http.ResponseWriter, r *http.Request) {
		total, healthy, cooling, unknown := pool.Stats()
		writeJSON(w, map[string]any{
			"status":        "ok",
			"strategy":      pool.Strategy(),
			"subscriptions": subscriptions,
			"nodes": map[string]int{
				"total":   total,
				"healthy": healthy,
				"cooling": cooling,
				"unknown": unknown,
			},
		})
	})
	// Health checks stay public; all inference and management routes go
	// through the auth middleware before the upstream gateway handler.
	router.Get("/healthz", gateway.ServeHTTP)
	router.Handle("/*", authMiddleware(clientKeys, internalKey)(gateway))
	return router
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
