package _generated

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/tinylib/msgp/msgp"
)

const claim = 0xffffffff // the largest count a header can carry

// allocated returns the bytes allocated while f runs. It reads the
// counters of the whole process: a test that uses it must not run in
// parallel with others.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// maxClaimAlloc is far above what decoding a few bytes may allocate, and
// far below what any of the claimed sizes would.
const maxClaimAlloc = 4 << 20

// A slice or map header that claims 2^32-1 elements, with no element
// behind it, is refused without allocating for the claim.
func TestPreallocClaims(t *testing.T) {
	field := func(name string, hdr func([]byte, uint32) []byte) []byte {
		b := msgp.AppendMapHeader(nil, 1)
		return hdr(msgp.AppendString(b, name), claim)
	}
	nested := msgp.AppendArrayHeader(msgp.AppendString(msgp.AppendMapHeader(nil, 1), "Nested"), 1)
	tuple := msgp.AppendString(msgp.AppendArrayHeader(nil, 2), "volume")
	// A field name of 2^32-1 bytes: the stream decoder reads it with
	// ReadMapKeyPtr.
	longName := append(msgp.AppendMapHeader(nil, 1), 0xdb, 0xff, 0xff, 0xff, 0xff, 'a', 'b', 'c')
	cases := []struct {
		name string
		msg  []byte
		into func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		}
	}{
		{"slice of structs", field("Elems", msgp.AppendArrayHeader), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocSlices{}
		}},
		{"slice of strings", field("Strings", msgp.AppendArrayHeader), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocSlices{}
		}},
		{"allownil slice", field("Nilable", msgp.AppendArrayHeader), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocSlices{}
		}},
		{"nested slice", msgp.AppendArrayHeader(nested, claim), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocSlices{}
		}},
		{"map of strings", field("Strs", msgp.AppendMapHeader), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocMaps{}
		}},
		{"map of structs", field("Elems", msgp.AppendMapHeader), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocMaps{}
		}},
		{"field name", longName, func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocSlices{}
		}},
		{"slice in a tuple", msgp.AppendArrayHeader(tuple, claim), func() interface {
			msgp.Unmarshaler
			msgp.Decodable
		} {
			return &PreallocTuple{}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/unmarshal", func(t *testing.T) {
			var err error
			n := allocated(func() { _, err = tc.into().UnmarshalMsg(tc.msg) })
			if !errors.Is(err, msgp.ErrShortBytes) {
				t.Errorf("error %v, want ErrShortBytes", err)
			}
			if n > maxClaimAlloc {
				t.Errorf("allocated %d bytes for a claim of %d elements in %d bytes", n, uint32(claim), len(tc.msg))
			}
		})
		t.Run(tc.name+"/decode", func(t *testing.T) {
			var err error
			n := allocated(func() { err = tc.into().DecodeMsg(msgp.NewReader(bytes.NewReader(tc.msg))) })
			if err == nil {
				t.Error("no error for a header without its elements")
			}
			if n > maxClaimAlloc {
				t.Errorf("allocated %d bytes for a claim of %d elements in %d bytes", n, uint32(claim), len(tc.msg))
			}
		})
	}
}

// A claim within the bytes left still does not allocate by the element
// size: memory follows the elements that arrive.
func TestPreallocUnmarshalAmplification(t *testing.T) {
	const count = 1 << 20 // one byte each would do; each element is 264 bytes
	b := msgp.AppendString(msgp.AppendMapHeader(nil, 1), "Elems")
	b = msgp.AppendArrayHeader(b, count)
	b = append(b, make([]byte, count)...) // enough bytes for the count, none a valid element
	var err error
	n := allocated(func() { _, err = (&PreallocSlices{}).UnmarshalMsg(b) })
	if err == nil {
		t.Fatal("no error for invalid elements")
	}
	if n > maxClaimAlloc {
		t.Fatalf("allocated %d bytes for %d claimed elements that never decoded", n, count)
	}
}

// Slices and maps longer than the preallocation limit decode whole, into
// a nil, a short and a long destination.
func TestPreallocLarge(t *testing.T) {
	const n = 5000 // above the generator's preallocLimit
	in := PreallocSlices{Nilable: []int{}}
	inMaps := PreallocMaps{Strs: map[string]string{}, Elems: map[string]PreallocElem{}}
	for i := range n {
		name := fmt.Sprint("element-", i)
		el := PreallocElem{Name: name}
		el.Pad[i%32] = int64(i)
		in.Elems = append(in.Elems, el)
		in.Strings = append(in.Strings, name)
		in.Nilable = append(in.Nilable, i)
		in.Nested = append(in.Nested, []int{i, i + 1})
		inMaps.Strs[name] = name
		inMaps.Elems[name] = el
	}
	msg, err := in.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, out *PreallocSlices) {
		t.Helper()
		if len(out.Elems) != n || len(out.Strings) != n || len(out.Nilable) != n || len(out.Nested) != n {
			t.Fatalf("%s: lengths %d %d %d %d, want %d", what, len(out.Elems), len(out.Strings), len(out.Nilable), len(out.Nested), n)
		}
		for i := range n {
			if out.Elems[i] != in.Elems[i] || out.Strings[i] != in.Strings[i] || out.Nilable[i] != i ||
				len(out.Nested[i]) != 2 || out.Nested[i][1] != i+1 {
				t.Fatalf("%s: element %d differs", what, i)
			}
		}
	}
	destinations := map[string]func() *PreallocSlices{
		"nil": func() *PreallocSlices { return &PreallocSlices{} },
		"short": func() *PreallocSlices {
			return &PreallocSlices{Elems: make([]PreallocElem, 3), Strings: make([]string, 3)}
		},
		"long": func() *PreallocSlices {
			return &PreallocSlices{Elems: make([]PreallocElem, 2*n), Strings: make([]string, 2*n), Nilable: make([]int, 2*n)}
		},
	}
	for name, dst := range destinations {
		out := dst()
		if left, err := out.UnmarshalMsg(msg); err != nil || len(left) != 0 {
			t.Fatalf("unmarshal into %s: %v, %d bytes left", name, err, len(left))
		}
		check("unmarshal into "+name, out)
		out = dst()
		if err := out.DecodeMsg(msgp.NewReader(bytes.NewReader(msg))); err != nil {
			t.Fatalf("decode into %s: %v", name, err)
		}
		check("decode into "+name, out)
	}

	msg, err = inMaps.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, decode := range []bool{false, true} {
		var out PreallocMaps
		if decode {
			err = out.DecodeMsg(msgp.NewReader(bytes.NewReader(msg)))
		} else {
			_, err = out.UnmarshalMsg(msg)
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Strs) != n || len(out.Elems) != n {
			t.Fatalf("maps: %d and %d entries, want %d", len(out.Strs), len(out.Elems), n)
		}
		for name, el := range inMaps.Elems {
			if out.Elems[name] != el || out.Strs[name] != name {
				t.Fatalf("maps: entry %s differs", name)
			}
		}
	}
}

func benchSlices(n int) (PreallocSlices, []byte) {
	var in PreallocSlices
	for i := range n {
		name := fmt.Sprint("element-", i)
		in.Elems = append(in.Elems, PreallocElem{Name: name})
		in.Strings = append(in.Strings, name)
	}
	msg, _ := in.MarshalMsg(nil)
	return in, msg
}

// The cost of growing instead of allocating by the header: below the
// preallocation limit nothing changes; above it the slice grows by append.
func BenchmarkPreallocUnmarshal(b *testing.B) {
	for _, n := range []int{100, 1000, 5000, 50000} {
		_, msg := benchSlices(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(msg)))
			for b.Loop() {
				var out PreallocSlices
				if _, err := out.UnmarshalMsg(msg); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkPreallocDecode(b *testing.B) {
	for _, n := range []int{100, 1000, 5000, 50000} {
		_, msg := benchSlices(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(msg)))
			rd := bytes.NewReader(msg)
			r := msgp.NewReader(rd)
			for b.Loop() {
				rd.Reset(msg)
				r.Reset(rd)
				var out PreallocSlices
				if err := out.DecodeMsg(r); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// In an unmarshaler a slice of a small base type is made at its claimed
// length at once, since the bytes-left check bounds the claim by the
// message: one allocation, not one per doubling.
func TestPreallocUnmarshalBaseOnce(t *testing.T) {
	in := PreallocSlices{Strings: make([]string, 5000), Nilable: make([]int, 5000)}
	msg, err := in.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	var out PreallocSlices
	if n := testing.AllocsPerRun(10, func() {
		out = PreallocSlices{}
		if _, err := out.UnmarshalMsg(msg); err != nil {
			t.Fatal(err)
		}
	}); n != 2 {
		t.Fatalf("%v allocations for two slices of 5000, want 2", n)
	}
	if len(out.Strings) != 5000 || len(out.Nilable) != 5000 {
		t.Fatalf("lengths %d and %d, want 5000", len(out.Strings), len(out.Nilable))
	}
}

// What that costs at most: a claim of base elements within the bytes left
// allocates the size of the largest small base type per byte received,
// 24 for time.Time, plus the allocator's rounding (measured: 13 KiB at
// 2^20+1 elements; up to 29.8 bytes per byte for a few KiB).
func TestPreallocUnmarshalBaseBound(t *testing.T) {
	const count = 1<<20 + 1 // not a power of two: the rounding is not zero
	b := msgp.AppendString(msgp.AppendMapHeader(nil, 1), "Times")
	b = msgp.AppendArrayHeader(b, count)
	b = append(b, make([]byte, count)...) // enough bytes for the count, none a valid time
	var err error
	n := allocated(func() { _, err = (&PreallocTimes{}).UnmarshalMsg(b) })
	if err == nil {
		t.Fatal("no error for invalid elements")
	}
	if n > 24*uint64(len(b))+64<<10 {
		t.Fatalf("allocated %d bytes for a message of %d", n, len(b))
	}
}

// A dense slice of a base type, the case TestPreallocUnmarshalBaseOnce
// made one allocation again.
func BenchmarkPreallocUnmarshalInts(b *testing.B) {
	for _, n := range []int{1000, 5000, 100000} {
		in := PreallocSlices{Nilable: make([]int, n)}
		for i := range in.Nilable {
			in.Nilable[i] = 1 << 30 // an int on 386 too
		}
		msg, err := in.MarshalMsg(nil)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				var out PreallocSlices
				if _, err := out.UnmarshalMsg(msg); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
