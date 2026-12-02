package id

import (
	"context"
	"errors"
	"fmt"
	"strings"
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

// TestPrint shows how IDs look: go test -run TestPrint -v
func TestPrint(u *testing.T) {
	row := func(kind string, id int) {
		fmt.Printf("%-22s %-17d %s\n", kind, id, Format(id))
	}
	fmt.Printf("%-22s %-17s %s\n", "source", "Int()", "String()")

	p, fail := memProvider(1)
	seq := p.New("accounts", 3)
	for range 5 {
		row("sequence", seq.Int()) // 1..5, range of 3 -> crosses a range
	}

	big, _ := memProvider(1_000_000_000)
	g := big.New("messages", 100)
	for range 3 {
		row("sequence 1e9", g.Int())
	}

	*fail = 1
	row("fallback (db down)", p.New("songs", 10).Int())

	sf := NewSnowflake(7)
	for range 3 {
		row("snowflake node=7", sf.Int())
	}

	row("max sequence", int(sfFlag-1))
	row("MaxSafe", MaxSafe)

	SetKey("my-secret")
	row("key=my-secret", 1)
	SetKey(DefaultKey)
	row("key=default", 1)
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

func TestPrefix(u *testing.T) {
	var got string
	p := &Provider{prefix: DefaultPrefix, fallback: newSnowflake(1), reserve: func(_ context.Context, name string, _ int64) (int64, int64, error) {
		got = name
		return 1, 10, nil
	}}
	p.New("accounts", 10).Int()
	if got != "remid_accounts" {
		u.Fatalf("default prefix: got %q", got)
	}
	p.Prefix("app_").New("accounts", 10).Int()
	if got != "app_accounts" {
		u.Fatalf("custom prefix: got %q", got)
	}
	p.Prefix("").New("accounts", 10).Int()
	if got != "accounts" {
		u.Fatalf("empty prefix: got %q", got)
	}

	for _, bad := range []string{"App_", "a-b", "a b"} {
		func() {
			defer func() {
				if recover() == nil {
					u.Errorf("Prefix(%q): expected panic", bad)
				}
			}()
			p.Prefix(bad)
		}()
	}

	// prefix+name: max 63 chars, must not start with a digit.
	p.Prefix("remid_")
	p.New(strings.Repeat("a", 63-len("remid_")), 1)
	for _, c := range []struct{ prefix, name string }{
		{"remid_", strings.Repeat("a", 64-len("remid_"))},
		{"", "1accounts"},
		{"1_", "accounts"},
		{"remid_", ""},
	} {
		func() {
			defer func() {
				if recover() == nil {
					u.Errorf("%q+%q: expected panic", c.prefix, c.name)
				}
			}()
			p.Prefix(c.prefix).New(c.name, 1)
		}()
	}
}

func TestRanges(u *testing.T) {
	p, _ := memProvider(1)
	g := p.New("a", 3)
	expect(u, g, 1, 10)
	if v, err := Parse(g.String()); err != nil || v != 11 {
		u.Fatalf("String: got %d, %v", v, err)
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
	start := time.Now()
	for range 1000 { // > 16 per ms: waits for the next ms
		id := g.Int()
		if id <= prev || id < int(sfFlag) || id > MaxSafe {
			u.Fatalf("got %d after %d", id, prev)
		}
		if node := id >> sfSeqBits & MaxNode; node != MaxNode {
			u.Fatalf("node %d", node)
		}
		prev = id
	}
	// Must not run ahead of the clock: 1000 IDs need >= 1000/16 ms.
	if ms := time.Since(start).Milliseconds(); ms < 1000/16-1 {
		u.Fatalf("1000 IDs in %d ms: clock ran ahead", ms)
	}
	if last := int64(prev) >> (sfNodeBits + sfSeqBits) & (1<<sfTimeBits - 1); last > sfNow()+1 {
		u.Fatalf("snowflake time %d ahead of clock %d", last, sfNow())
	}
	generate(u, []Generator{NewSnowflake(1), NewSnowflake(2)}, 8, 500)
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
	fmt.Println(accounts.Int())
	s := accounts.String() // 11 chars, e.g. "1x9k2m4q0zb"
	v, _ := Parse(s)
	fmt.Println(len(s), v)
	// Output:
	// 1
	// 11 2
}
