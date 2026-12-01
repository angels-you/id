package id

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration tests need a writable PostgreSQL; they are skipped without it:
//
//	ID_TEST_POSTGRES=postgres://user:pass@localhost:5432/db go test -race ./...
func testURL() string { return os.Getenv("ID_TEST_POSTGRES") }

func testPool(u testing.TB) *pgxpool.Pool {
	u.Helper()
	if testURL() == "" {
		u.Skip("ID_TEST_POSTGRES not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testURL())
	if err != nil {
		u.Fatal(err)
	}
	u.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		u.Skipf("postgres unavailable: %v", err)
	}
	return pool
}

// seqName returns a unique sequence name and drops its SEQUENCE after the test.
func seqName(u testing.TB, pool *pgxpool.Pool) string {
	name := fmt.Sprintf("test_%d", time.Now().UnixNano())
	u.Cleanup(func() {
		pool.Exec(context.Background(), "DROP SEQUENCE IF EXISTS "+DefaultPrefix+name)
	})
	return name
}

func TestPostgresRanges(u *testing.T) {
	pool := testPool(u)
	name := seqName(u, pool)
	expect(u, NewPostgres(1, pool).New(name, 3), 1, 10)
}

func TestPostgresPrefix(u *testing.T) {
	pool := testPool(u)
	ctx := context.Background()
	name := seqName(u, pool)
	u.Cleanup(func() { pool.Exec(context.Background(), "DROP SEQUENCE IF EXISTS test_pfx_"+name) })

	expect(u, NewPostgres(1, pool).Prefix("test_pfx_").New(name, 10), 1, 1)

	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relkind = 'S' AND relname = ANY($1)`,
		[]string{"test_pfx_" + name, DefaultPrefix + name}).Scan(&n); err != nil {
		u.Fatal(err)
	}
	if n != 1 {
		u.Fatalf("want only test_pfx_%s, found %d sequences", name, n)
	}
	// The default prefix is an independent sequence.
	expect(u, NewPostgres(1, pool).New(name, 10), 1, 1)
}

func TestPostgresIndependentSequences(u *testing.T) {
	pool := testPool(u)
	db := NewPostgres(1, pool)
	a, b := db.New(seqName(u, pool), 10), db.New(seqName(u, pool), 10)
	for want := 1; want <= 15; want++ {
		if got := a.Int(); got != want {
			u.Fatalf("a: got %d, want %d", got, want)
		}
		if got := b.Int(); got != want {
			u.Fatalf("b: got %d, want %d", got, want)
		}
	}

}

// The step stored in the database wins, so instances with a different step
// still get non-overlapping ranges.
func TestPostgresDifferentSteps(u *testing.T) {
	pool := testPool(u)
	name := seqName(u, pool)

	a := NewPostgres(1, pool).New(name, 100)
	b := NewPostgres(1, pool).New(name, 5)

	expect(u, a, 1, 1)
	expect(u, b, 101, 200)
	expect(u, a, 2, 100)
	expect(u, a, 201, 201)

	fmt.Println(a.Int(), a.String(), a.Uint())
	fmt.Println(a.Int(), a.String(), a.Uint())
	fmt.Println(a.Int(), a.String(), a.Uint())
	fmt.Println(a.Int(), a.String(), a.Uint())
	fmt.Println(a.Int(), a.String(), a.Uint())
}

func TestPostgresMultipleInstances(u *testing.T) {
	pool := testPool(u)
	name := seqName(u, pool)

	gens := make([]Generator, 4)
	for i := range gens {
		p, err := pgxpool.New(context.Background(), testURL())
		if err != nil {
			u.Fatal(err)
		}
		u.Cleanup(p.Close)
		gens[i] = NewPostgres(i, p).New(name, 13) // unique node; concurrent lazy CREATE
	}
	for id := range generate(u, gens, 8, 300) {
		if id >= int(sfFlag) {
			u.Fatalf("unexpected fallback ID %d", id)
		}
	}
}

func TestPostgresSequenceLimit(u *testing.T) {
	pool := testPool(u)
	ctx := context.Background()
	name := seqName(u, pool)
	db := NewPostgres(1, pool)

	if _, _, err := db.reserve(ctx, DefaultPrefix+name, 5); err != nil { // creates the sequence
		u.Fatal(err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf("ALTER SEQUENCE %s RESTART WITH %d", DefaultPrefix+name, sfFlag-5)); err != nil {
		u.Fatal(err)
	}
	g := db.New(name, 5)
	expect(u, g, int(sfFlag-5), int(sfFlag-1))

	if _, _, err := db.reserve(ctx, DefaultPrefix+name, 5); err == nil {
		u.Fatal("expected MAXVALUE error")
	}
	if id := g.Int(); id < int(sfFlag) {
		u.Fatalf("expected fallback, got %d", id)
	}
}

func TestPostgresUnavailable(u *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://user@127.0.0.1:1/db?connect_timeout=1")
	if err != nil {
		u.Fatal(err)
	}
	defer pool.Close()
	db := NewPostgres(1, pool)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, _, err := db.reserve(ctx, DefaultPrefix+"a", 10); err == nil {
		u.Fatal("expected error")
	}

	// Int falls back to snowflake; only the first call waits for the database.
	g := db.New("a", 10)
	if id := g.Int(); id < int(sfFlag) {
		u.Fatalf("expected fallback, got %d", id)
	}
	start := time.Now()
	for range 1000 {
		g.Int()
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		u.Fatalf("fallback calls hit the database: %v", d)
	}
}

// One round-trip: nextval on an existing sequence.
func BenchmarkPostgresReserve(u *testing.B) {
	pool := testPool(u)
	ctx := context.Background()
	db := NewPostgres(1, pool)
	name := seqName(u, pool)
	if _, _, err := db.reserve(ctx, DefaultPrefix+name, 1); err != nil {
		u.Fatal(err)
	}
	u.ReportAllocs()
	for u.Loop() {
		if _, _, err := db.reserve(ctx, DefaultPrefix+name, 1); err != nil {
			u.Fatal(err)
		}
	}
}

// Amortized cost of Int with a real database, per step.
func BenchmarkPostgresInt(u *testing.B) {
	pool := testPool(u)
	for _, step := range []int{1, 100, 1000, 100000} {
		u.Run(fmt.Sprintf("step=%d", step), func(u *testing.B) {
			g := NewPostgres(1, pool).New(seqName(u, pool), step)
			u.ReportAllocs()
			for u.Loop() {
				g.Int()
			}
		})
	}
}

func BenchmarkPostgresIntParallel(u *testing.B) {
	pool := testPool(u)
	g := NewPostgres(1, pool).New(seqName(u, pool), 1000)
	u.ReportAllocs()
	u.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			g.Int()
		}
	})
}
