package store

import (
	"context"
	"math/rand"
	"sync"
	"testing"
	"time"
)

// A request that's canceled mid-query interrupts it, and database/sql then
// replaces the connection. A memory database must outlive that: tests stop
// runners mid-poll all the time.
func TestMemoryDatabaseSurvivesCanceledQueries(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if _, err := s.EnsureUser(ctx, "dev"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ctx, cancel := context.WithTimeout(ctx, time.Duration(rand.Intn(300))*time.Microsecond)
				var n int
				_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM owners`).Scan(&n)
				cancel()
			}
		}()
	}
	wg.Wait()
	if _, err := s.EnsureUser(ctx, "dev"); err != nil {
		t.Fatalf("after canceled queries: %v", err)
	}
}

func TestMemoryDatabasesAreSeparate(t *testing.T) {
	ctx := context.Background()
	a, b := open(t), open(t)
	if _, err := a.EnsureUser(ctx, "aisha"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := b.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM owners`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the other store has %d owners, %v", n, err)
	}
}
