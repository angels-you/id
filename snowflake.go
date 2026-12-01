package id

import (
	"fmt"
	"strconv"
	"sync"
	"time"
)

// Snowflake ID layout (63 bits, always positive):
//
//	1 bit flag | 41 bits ms since sfEpoch | 10 bits node | 11 bits counter
//
// The flag bit (1<<62) keeps snowflake IDs above every sequence ID, which are
// capped below sfFlag, so the fallback never collides with a sequence.
// 41 bits of milliseconds last ~69 years from sfEpoch.
const (
	sfNodeBits = 10
	sfSeqBits  = 11
	sfFlag     = int64(1) << 62
	MaxNode    = 1<<sfNodeBits - 1
)

var sfEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type snowflake struct {
	mu   sync.Mutex
	node int64
	ms   int64
	seq  int64
}

// NewSnowflake returns a time-based Generator. node (0-1023) must be unique
// per running instance; otherwise NewSnowflake panics.
func NewSnowflake(node int) Generator {
	return newSnowflake(node)
}

func newSnowflake(node int) *snowflake {
	if node < 0 || node > MaxNode {
		panic(fmt.Sprintf("id: node must be 0-%d, got %d", MaxNode, node))
	}
	return &snowflake{node: int64(node)}
}

func (s *snowflake) Int() int       { return int(s.nextID()) }
func (s *snowflake) Uint() uint     { return uint(s.nextID()) }
func (s *snowflake) String() string { return strconv.FormatInt(s.nextID(), 10) }

func (s *snowflake) nextID() int64 {
	now := time.Since(sfEpoch).Milliseconds()

	s.mu.Lock()
	defer s.mu.Unlock()

	if now > s.ms {
		s.ms, s.seq = now, 0
	} else {
		// Same ms, or the clock went back: keep counting from the last ms;
		// on counter overflow borrow the next ms instead of sleeping.
		s.seq++
		if s.seq>>sfSeqBits != 0 {
			s.ms, s.seq = s.ms+1, 0
		}
	}
	return sfFlag | s.ms<<(sfNodeBits+sfSeqBits) | s.node<<sfSeqBits | s.seq
}
