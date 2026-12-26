package main

import (
	"testing"
	"time"
)

// The load test must never reach production (ADR 0027).
func TestOnlyALocalDatabase(t *testing.T) {
	for url, ok := range map[string]bool{
		"postgresql://postgres:postgres@127.0.0.1:44322/postgres":             true,
		"postgresql://postgres:postgres@localhost:44322/postgres":             true,
		"postgresql://postgres:x@db.example.com:5432/postgres":                false,
		"postgresql://postgres:x@10.0.0.1:5432/postgres":                      false,
		"postgresql://postgres:x@127.0.0.1:5432,db.example.com:5432/postgres": false,
		"": false,
	} {
		if _, err := localDatabase(url); (err == nil) != ok {
			t.Errorf("localDatabase(%q): %v, want ok = %v", url, err, ok)
		}
	}
}

func TestPercentile(t *testing.T) {
	var hundred []time.Duration
	for i := 1; i <= 100; i++ {
		hundred = append(hundred, time.Duration(i))
	}
	for p, want := range map[int]time.Duration{50: 50, 95: 95, 99: 99, 100: 100} {
		if got := percentile(hundred, p); got != want {
			t.Errorf("p%d of 1 to 100 = %d, want %d", p, got, want)
		}
	}
	if got := percentile([]time.Duration{7, 8, 9}, 50); got != 8 {
		t.Errorf("p50 of 7, 8, 9 = %d", got)
	}
	if got := percentile(nil, 99); got != 0 {
		t.Errorf("p99 of nothing = %d", got)
	}
}
