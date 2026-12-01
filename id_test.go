package id

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
	//go test -race ./...
	//go test -bench=. -benchmem
)

// memProvider is an in-memory backend; fail makes the next n reserves fail.
func memProvider(start int64) (*Provider, *int) {
	var (
		mu   sync.Mutex
		last = map[string]int64{}
		fail = new(int)
	)
	return &Provider{fallback: newSnowflake(1), reserve: func(ctx context.Context, name string, step int64) (int64, int64, error) {
		mu.Lock()
		defer mu.Unlock()
		if *fail > 0 {
			*fail--
			return 0, 0, errors.New("unavailable")
		}
		if _, ok := last[name]; !ok {
			last[name] = start - 1
		}
		from := last[name] + 1
		last[name] += step
		return from, last[name], nil
	}}, fail
}

func expect(u *testing.T, g Generator, from, to int) {
	u.Helper()
	for want := from; ; want++ {
		if got := g.Int(); got != want {
			u.Fatalf("got %d, want %d", got, want)
		}
		if want == to { // want <= to would never end at MaxInt64
			return
		}
	}
}

func TestNewValidation(u *testing.T) {
	p, _ := memProvider(1)
	for _, c := range []struct {
		name string
		step int
	}{{"", 1}, {"Accounts", 1}, {"a-b", 1}, {string(make([]byte, 51)), 1}, {"a", 0}, {"a", -1}} {
		func() {
			defer func() {
				if recover() == nil {
					u.Errorf("New(%q, %d): expected panic", c.name, c.step)
				}
			}()
			p.New(c.name, c.step)
		}()
	}
	p.New("accounts_2", 1000)
}

func TestRanges(u *testing.T) {
	p, _ := memProvider(1)
	g := p.New("a", 3)
	expect(u, g, 1, 10)
	if s := g.String(); s != "11" {
		u.Fatalf("String: got %q", s)
	}
}

func TestIndependentSequences(u *testing.T) {
	p, _ := memProvider(1)
	a, b := p.New("a", 10), p.New("b", 100)
	for want := 1; want <= 20; want++ {
		if got := a.Int(); got != want {
			u.Fatalf("a: got %d, want %d", got, want)
		}
		if got := b.Int(); got != want {
			u.Fatalf("b: got %d, want %d", got, want)
		}
	}
}

func TestUint(u *testing.T) {
	p, _ := memProvider(1)
	g := p.New("a", 10)
	if a, b := g.Uint(), g.Uint(); a != 1 || b != 2 {
		u.Fatalf("got %d, %d", a, b)
	}
}

// While the backend fails, IDs come from snowflake; the backend is retried
// once per retryInterval.
func TestFallback(u *testing.T) {
	defer func(d time.Duration) { retryInterval = d }(retryInterval)
	retryInterval = 50 * time.Millisecond

	p, fail := memProvider(1)
	*fail = 1
	g := p.New("a", 10)

	a, b := g.Int(), g.Int() // second call must not hit the backend
	if a < int(sfFlag) || b <= a {
		u.Fatalf("fallback IDs: %d, %d", a, b)
	}
	time.Sleep(60 * time.Millisecond)
	expect(u, g, 1, 10)
}

// Sequence IDs stay below sfFlag; past it the generator falls back.
func TestSequenceLimit(u *testing.T) {
	p, _ := memProvider(sfFlag - 5)
	g := p.New("a", 5)
	expect(u, g, int(sfFlag-5), int(sfFlag-1))
	if id := g.Int(); id < int(sfFlag) {
		u.Fatalf("expected fallback, got %d", id)
	}
}

func TestSnowflake(u *testing.T) {
	for _, n := range []int{-1, MaxNode + 1} {
		func() {
			defer func() {
				if recover() == nil {
					u.Errorf("NewSnowflake(%d): expected panic", n)
				}
			}()
			NewSnowflake(n)
		}()
	}

	g := NewSnowflake(MaxNode)
	prev := 0
	for range 10000 { // > 2048 per ms: borrows next ms
		id := g.Int()
		if id <= prev || id < int(sfFlag) {
			u.Fatalf("got %d after %d", id, prev)
		}
		if node := id >> sfSeqBits & MaxNode; node != MaxNode {
			u.Fatalf("node %d", node)
		}
		prev = id
	}
	generate(u, []Generator{NewSnowflake(1), NewSnowflake(2)}, 8, 5000)
}

// generate takes n IDs in each of workers goroutines per generator and fails
// on duplicates or zero.
func generate(u *testing.T, gens []Generator, workers, n int) map[int]struct{} {
	u.Helper()
	var (
		mu   sync.Mutex
		seen = make(map[int]struct{}, len(gens)*workers*n)
		wg   sync.WaitGroup
	)
	for _, g := range gens {
		for range workers {
			wg.Go(func() {
				local := make([]int, n)
				for i := range local {
					local[i] = g.Int()
				}
				mu.Lock()
				defer mu.Unlock()
				for _, id := range local {
					seen[id] = struct{}{}
				}
			})
		}
	}
	wg.Wait()
	if _, zero := seen[0]; zero {
		u.Fatal("got ID 0")
	}
	if want := len(gens) * workers * n; len(seen) != want {
		u.Fatalf("got %d unique IDs, want %d", len(seen), want)
	}
	return seen
}

func TestConcurrent(u *testing.T) {
	p, _ := memProvider(1)
	generate(u, []Generator{p.New("a", 7), p.New("a", 7)}, 16, 1000)
}

func benchGenerator() Generator {
	p := &Provider{reserve: func(context.Context, string, int64) (int64, int64, error) {
		return 1, sfFlag - 1, nil
	}}
	return p.New("bench", 1000)
}

func BenchmarkInt(u *testing.B) {
	g := benchGenerator()
	u.ReportAllocs()
	for u.Loop() {
		g.Int()
	}
}

func BenchmarkString(u *testing.B) {
	g := benchGenerator()
	u.ReportAllocs()
	for u.Loop() {
		_ = g.String()
	}
}

// Each goroutine uses its own sequence: no shared mutex.
func BenchmarkIntParallelSequences(u *testing.B) {
	u.ReportAllocs()
	u.RunParallel(func(pb *testing.PB) {
		g := benchGenerator()
		for pb.Next() {
			g.Int()
		}
	})
}

func BenchmarkIntParallel(u *testing.B) {
	g := benchGenerator()
	u.ReportAllocs()
	u.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			g.Int()
		}
	})
}

func BenchmarkSnowflake(u *testing.B) {
	g := NewSnowflake(1)
	u.ReportAllocs()
	for u.Loop() {
		g.Int()
	}
}

func BenchmarkSnowflakeParallel(u *testing.B) {
	g := NewSnowflake(1)
	u.ReportAllocs()
	u.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			g.Int()
		}
	})
}

func ExampleProvider_New() {
	p, _ := memProvider(1)
	accounts := p.New("accounts", 1000)
	fmt.Println(accounts.Int(), accounts.String())
	// Output: 1 2
}
