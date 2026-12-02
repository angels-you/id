package id

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func TestFormatRoundTrip(u *testing.T) {
	ids := []int{1, 2, 3, 1000, int(sfFlag - 1), int(sfFlag), MaxSafe}
	for range 100000 {
		ids = append(ids, rand.IntN(MaxSafe)+1)
	}
	for _, id := range ids {
		s := Format(id)
		if len(s) != StringLen || strings.Trim(s, alphabet) != "" {
			u.Fatalf("Format(%d) = %q", id, s)
		}
		got, err := Parse(s)
		if err != nil || got != id {
			u.Fatalf("Parse(Format(%d)) = %d, %v", id, got, err)
		}
	}
}

// Every 53-bit value maps to a distinct string: check a dense block.
func TestFormatUnique(u *testing.T) {
	seen := make(map[string]struct{}, 200000)
	for id := 1; id <= 200000; id++ {
		s := Format(id)
		if _, dup := seen[s]; dup {
			u.Fatalf("duplicate %q at %d", s, id)
		}
		seen[s] = struct{}{}
	}
}

// Neighbouring IDs must not look alike.
func TestFormatScrambles(u *testing.T) {
	a, b := Format(1000), Format(1001)
	same := 0
	for i := range StringLen {
		if a[i] == b[i] {
			same++
		}
	}
	if same > 4 {
		u.Fatalf("%q and %q are too similar", a, b)
	}
}

func TestSetKey(u *testing.T) {
	defer SetKey(DefaultKey)

	def := Format(42)
	SetKey("secret")
	other := Format(42)
	if def == other {
		u.Fatal("different keys gave the same string")
	}
	if v, err := Parse(other); err != nil || v != 42 {
		u.Fatalf("Parse with new key: %d, %v", v, err)
	}
	if v, err := Parse(def); err == nil && v == 42 {
		u.Fatal("string of another key parsed to the same ID")
	}
}

func TestParseInvalid(u *testing.T) {
	for _, s := range []string{
		"", "abc", "0000000000",
		strings.ToUpper(Format(5)),
		Format(5)[:10] + "-",
		"zzzzzzzzzzz", // > 2^53
		"0" + Format(5)[1:],
		Format(5)[:5] + "0" + Format(5)[6:],
	} {
		if _, err := Parse(s); err == nil {
			u.Errorf("Parse(%q): expected error", s)
		}
	}
	// Format(0) is valid as a string but 0 is never an ID.
	if _, err := Parse(Format(0)); err == nil {
		u.Error("Parse(Format(0)): expected error")
	}
}

func TestGeneratorParse(u *testing.T) {
	for _, g := range []Generator{NewSnowflake(3), benchGenerator()} {
		s := g.String()
		want, err := Parse(s)
		if err != nil {
			u.Fatalf("Parse(%q): %v", s, err)
		}
		if got := g.Parse(s); got != want || got == 0 {
			u.Fatalf("g.Parse(%q) = %d, want %d", s, got, want)
		}
		for _, bad := range []string{"", "bad", "0" + s[1:], strings.ToUpper(s)} {
			if got := g.Parse(bad); got != 0 {
				u.Fatalf("g.Parse(%q) = %d, want 0", bad, got)
			}
		}
	}
}

func BenchmarkFormat(u *testing.B) {
	u.ReportAllocs()
	var id int
	for u.Loop() {
		id++
		_ = Format(id)
	}
}

func BenchmarkParse(u *testing.B) {
	s := Format(123456789)
	u.ReportAllocs()
	for u.Loop() {
		Parse(s)
	}
}
