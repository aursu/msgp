package gen

import "testing"

// A slice is made at its claimed length at once only for a base type of a
// known small size, never for a shim, whichever of its two functions it
// names, nor for a type of the user's.
func TestSmallBase(t *testing.T) {
	cases := []struct {
		name string
		elem Elem
		want bool
	}{
		{"int", &BaseElem{Value: Int}, true},
		{"time.Time", &BaseElem{Value: Time}, true},
		{"[]byte", &BaseElem{Value: Bytes}, true},
		{"shim, both functions", &BaseElem{Value: String, ShimToBase: "to", ShimFromBase: "from"}, false},
		{"shim, decode function only", &BaseElem{Value: Intf, ShimFromBase: "from"}, false},
		{"shim, encode function only", &BaseElem{Value: Intf, ShimToBase: "to"}, false},
		{"extension", &BaseElem{Value: Ext}, false},
		{"binary marshaler", &BaseElem{Value: BinaryMarshaler}, false},
		{"struct", &Struct{}, false},
	}
	for _, c := range cases {
		if got := smallBase(c.elem); got != c.want {
			t.Errorf("%s: smallBase %v, want %v", c.name, got, c.want)
		}
	}
}
