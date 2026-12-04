package _generated

import "time"

//go:generate msgp

// Types for the tests of bounded preallocation: a decoder must not
// allocate a slice or a map on the word of its header alone.

type PreallocElem struct {
	Name string
	Pad  [32]int64 // a large element: a claimed count times this is the harm
}

type PreallocSlices struct {
	Elems   []PreallocElem
	Strings []string
	Nilable []int `msg:",allownil"`
	Nested  [][]int
}

type PreallocMaps struct {
	Strs  map[string]string
	Elems map[string]PreallocElem
}

//msgp:tuple PreallocTuple
type PreallocTuple struct {
	Volume string
	Elems  []PreallocElem
}

// PreallocTimes holds the largest small base type, 24 bytes on 64-bit.
type PreallocTimes struct {
	Times []time.Time
}
