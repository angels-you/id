package id

// Generator returns unique IDs of one sequence. Safe for concurrent use.
type Generator interface {
	Int() int
	Uint() uint
	String() string   // 11 chars [1-9a-z], see Format/Parse
	Parse(string) int // ID of a String() value; 0 if invalid
}
