package id

import (
	"errors"
	"hash/fnv"
)

// String IDs: the 53-bit ID is shuffled by a keyed reversible permutation
// (Feistel network) and written as 11 chars of [1-9a-z] (no "0"). Neighbouring IDs give
// unrelated strings, so order and count are hidden; Parse reverses it.
//
// This is obfuscation, not encryption. The key must be the same on all
// instances and never change, or old strings stop parsing to the same IDs.

const (
	StringLen = 11 // 35^11 > 2^53

	fBits   = 27 // Feistel works on 54 bits (2 x 27), cycle-walked into 53
	fMask   = 1<<fBits - 1
	fRounds = 6
	idSpace = int64(1) << 53

	alphabet = "123456789abcdefghijklmnopqrstuvwxyz" // no "0"
	base     = uint64(len(alphabet))
)

// DefaultKey is used until SetKey is called. It is public (it is in the
// source), so set your own key in production.
const DefaultKey = "remid"

var (
	roundKeys = deriveKeys(DefaultKey)

	ErrInvalid = errors.New("id: invalid string id")
)

// SetKey sets the secret used by String, Format and Parse. Call it once at
// startup, before IDs are formatted; it is not safe to call concurrently.
func SetKey(secret string) {
	roundKeys = deriveKeys(secret)
}

func deriveKeys(secret string) (k [fRounds]uint64) {
	h := fnv.New64a()
	h.Write([]byte(secret))
	seed := h.Sum64()
	for i := range k {
		seed += 0x9e3779b97f4a7c15
		k[i] = mix(seed)
	}
	return k
}

// mix is the splitmix64 finalizer.
func mix(z uint64) uint64 {
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return z ^ z>>31
}

func feistel(x uint64) uint64 {
	l, r := x>>fBits, x&fMask
	for _, k := range roundKeys {
		l, r = r, l^(mix(r^k)&fMask)
	}
	return l<<fBits | r
}

func feistelInv(x uint64) uint64 {
	l, r := x>>fBits, x&fMask
	for i := fRounds - 1; i >= 0; i-- {
		l, r = r^(mix(l^roundKeys[i])&fMask), l
	}
	return l<<fBits | r
}

// Format returns the string form of id (0 <= id < 2^53).
func Format(id int) string { return format(int64(id)) }

func format(id int64) string {
	if id < 0 || id >= idSpace {
		panic("id: Format: id out of range")
	}
	x := feistel(uint64(id))
	for x >= uint64(idSpace) { // cycle-walk back into 53 bits
		x = feistel(x)
	}
	var b [StringLen]byte
	for i := StringLen - 1; i >= 0; i-- {
		b[i] = alphabet[x%base]
		x /= base
	}
	return string(b[:])
}

// parse is Parse without the error: 0 is never a valid ID.
func parse(s string) int {
	v, _ := Parse(s)
	return v
}

// Parse returns the ID of a string produced by String or Format.
func Parse(s string) (int, error) {
	if len(s) != StringLen {
		return 0, ErrInvalid
	}
	var x uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '1' && c <= '9':
			c -= '1'
		case c >= 'a' && c <= 'z':
			c -= 'a' - 9
		default:
			return 0, ErrInvalid
		}
		x = x*base + uint64(c)
	}
	if x >= uint64(idSpace) {
		return 0, ErrInvalid
	}
	x = feistelInv(x)
	for x >= uint64(idSpace) {
		x = feistelInv(x)
	}
	if x == 0 {
		return 0, ErrInvalid
	}
	return int(x), nil
}
