package _generated

//go:generate msgp

// Recursive types for the tests of the size hints of recursive slices and
// maps: each level of a message carries a header of its own.

type RecSlice struct {
	Pad  [20]int64
	Kids []RecSlice
}

type RecMap struct {
	Name string
	Pad  [20]int64
	Kids map[string]RecMap
}
