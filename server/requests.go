package server

import (
	"context"
	"log"
	"time"

	"Yokify/proxy"
)

// requestsEvery is how often the request counts are saved.
const requestsEvery = time.Minute

// CountRequests saves the router's request counts once a minute until ctx
// ends. A router that doesn't count leaves it nothing to do.
func (s *Server) CountRequests(ctx context.Context) {
	if _, ok := s.router.(proxy.Counter); !ok {
		return
	}
	tick := time.NewTicker(requestsEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.SaveRequests(ctx)
		}
	}
}

// SaveRequests adds the requests counted since the last save to the
// database. Yōkify calls it once more when it stops, after the routes close.
func (s *Server) SaveRequests(ctx context.Context) {
	counter, ok := s.router.(proxy.Counter)
	if !ok {
		return
	}
	counts := counter.TakeRequests()
	if len(counts) == 0 {
		return
	}
	if err := s.db.AddRequests(ctx, time.Now(), counts); err != nil {
		log.Printf("save request counts: %v", err)
	}
}

// requests24h returns each function's requests in the last 24 hours, by
// name: the current hour and the 23 before it. It is nil when the router
// doesn't count or the counts can't be read.
func (s *Server) requests24h(ctx context.Context) map[string]int64 {
	if _, ok := s.router.(proxy.Counter); !ok {
		return nil
	}
	s.SaveRequests(ctx) // so the count is up to the moment
	counts, err := s.db.RequestsSince(ctx, time.Now().Add(-23*time.Hour))
	if err != nil {
		log.Printf("read request counts: %v", err)
		return nil
	}
	return counts
}

// requestsOf is one function's count out of requests24h, nil if there is none.
func requestsOf(counts map[string]int64, name string) *int64 {
	if counts == nil {
		return nil
	}
	n := counts[name]
	return &n
}
