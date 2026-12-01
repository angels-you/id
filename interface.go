package id

// Generator returns unique IDs of one sequence. Safe for concurrent use.
type Generator interface {
	Int() int
	Uint() uint
	String() string
}
