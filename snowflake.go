package id

import (
	"fmt"
	"sync"
	"time"
)

// Snowflake ID layout (53 bits, so IDs are exact in JavaScript numbers):
//
//	1 bit flag | 40 bits ms since sfEpoch | 8 bits node | 4 bits counter
//
// The flag bit (1<<52) keeps snowflake IDs above every sequence ID, which are
// capped below sfFlag, so the fallback never collides with a sequence.
// All IDs are <= MaxSafe (2^53-1, JavaScript Number.MAX_SAFE_INTEGER).
// 40 bits of milliseconds last ~34 years from sfEpoch (until 2060).
// Throughput: 16 IDs per ms (16 000/s) per node.
const (
	sfTimeBits = 40
	sfNodeBits = 8
	sfSeqBits  = 4
	sfFlag     = int64(1) << (sfTimeBits + sfNodeBits + sfSeqBits)
	sfSeqMax   = 1<<sfSeqBits - 1

	MaxNode = 1<<sfNodeBits - 1 // 255
	MaxSafe = 1<<53 - 1         // largest ID ever returned

	// On counter overflow the generator waits for the next ms, but not longer
	// than this if the clock went back.
	sfMaxWait = 100 // ms
)

var sfEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

type snowflake struct {
	mu   sync.Mutex
	node int64
	ms   int64
	seq  int64
}

// NewSnowflake returns a time-based Generator. node (0-255) must be unique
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

func (s *snowflake) Int() int             { return int(s.nextID()) }
func (s *snowflake) Uint() uint           { return uint(s.nextID()) }
func (s *snowflake) String() string       { return format(s.nextID()) }
func (s *snowflake) Parse(str string) int { return parse(str) }

func sfNow() int64 { return time.Since(sfEpoch).Milliseconds() }

func (s *snowflake) nextID() int64 {
	now := sfNow()

	s.mu.Lock()
	defer s.mu.Unlock()

	switch {
	case now > s.ms:
		s.ms, s.seq = now, 0
	case s.seq < sfSeqMax:
		s.seq++ // same ms, or the clock went back: keep counting from the last ms
	default:
		// Counter exhausted: wait for the next ms instead of running ahead of
		// the clock, so IDs stay unique across restarts.
		for now <= s.ms && s.ms-now < sfMaxWait {
			time.Sleep(100 * time.Microsecond)
			now = sfNow()
		}
		s.ms, s.seq = max(now, s.ms+1), 0
	}
	if s.ms >= 1<<sfTimeBits {
		panic("id: snowflake time overflow (40 bits since 2026)")
	}
	return sfFlag | s.ms<<(sfNodeBits+sfSeqBits) | s.node<<sfSeqBits | s.seq
}
