// Package id generates unique IDs by reserving ranges in a storage backend
// (PostgreSQL, ...) and handing them out from memory.
//
//	db := id.NewPostgres(node, pool)
//	accounts := db.New("accounts", 1000)
//	accounts.Int()
//
// Unused IDs of a reserved range are lost on restart; gaps are expected.
// If the backend fails when a range runs out, the Generator returns snowflake
// IDs (>= 1<<62, never colliding with sequence IDs) and retries the backend at
// most once per retryInterval.
package id

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"
)

const (
	maxNameLen     = 50
	attemptTimeout = time.Second
)

var retryInterval = time.Second

// Provider creates Generators backed by one storage. Each backend
// (NewPostgres, ...) only implements range reservation.
type Provider struct {
	// reserve atomically reserves the next range [from, to] of name.
	// step is a hint; the backend may return ranges of another size.
	reserve func(ctx context.Context, name string, step int64) (from, to int64, err error)

	// fallback issues IDs while the backend is failing.
	fallback *snowflake
}

// New returns a Generator for the named sequence. It does not touch storage
// until the first ID is requested. name must be 1-50 chars of [a-z0-9_],
// step > 0; otherwise New panics.
func (p *Provider) New(name string, step int) Generator {
	if !validName(name) {
		panic(fmt.Sprintf("id: invalid sequence name %q", name))
	}
	if step <= 0 || int64(step) >= sfFlag {
		panic(fmt.Sprintf("id: step must be in 1..2^62-1, got %d", step))
	}
	return &sequence{p: p, name: name, step: int64(step)}
}

type sequence struct {
	mu      sync.Mutex
	p       *Provider
	name    string
	step    int64
	next    int64 // 0 = no range available
	last    int64
	retryAt time.Time // backend failed; use fallback until then
}

func (s *sequence) Int() int       { return int(s.nextID()) }
func (s *sequence) Uint() uint     { return uint(s.nextID()) }
func (s *sequence) String() string { return strconv.FormatInt(s.nextID(), 10) }

func (s *sequence) nextID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.next == 0 {
		if time.Now().Before(s.retryAt) {
			return s.p.fallback.nextID()
		}
		ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
		from, to, err := s.p.reserve(ctx, s.name, s.step)
		cancel()
		if err != nil || from < 1 || to < from || to >= sfFlag {
			s.retryAt = time.Now().Add(retryInterval)
			return s.p.fallback.nextID()
		}
		s.next, s.last = from, to
	}

	id := s.next
	if id == s.last {
		s.next = 0
	} else {
		s.next++
	}
	return id
}

func validName(name string) bool {
	if name == "" || len(name) > maxNameLen {
		return false
	}
	for _, c := range []byte(name) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}
