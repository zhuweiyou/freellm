package app

import "sync"

type statsStore struct {
	mu     sync.Mutex
	counts map[string]int64
}

func newStatsStore() *statsStore {
	return &statsStore{counts: make(map[string]int64)}
}

func (s *statsStore) Get(key string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[key]
}

func (s *statsStore) Add(key string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.counts[key] += n
}
