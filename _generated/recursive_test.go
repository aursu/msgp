package _generated

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/tinylib/msgp/msgp"
)

// recursiveMessage nests depth levels of {"Kids": [...]} (or {"Kids":
// {"k": ...}} with isMap), each Kids header a 32-bit one, around an empty
// struct. With valid set each header claims one entry, a valid message;
// otherwise each claims the bytes left after it, which passes the
// unmarshalers' short-bytes check.
func recursiveMessage(depth int, isMap, valid bool) []byte {
	var b []byte
	var offs []int
	for range depth {
		b = msgp.AppendMapHeader(b, 1)
		b = msgp.AppendString(b, "Kids")
		offs = append(offs, len(b))
		if isMap {
			b = append(b, 0xdf, 0, 0, 0, 0)
			b = msgp.AppendString(b, "k")
		} else {
			b = append(b, 0xdd, 0, 0, 0, 0)
		}
	}
	b = msgp.AppendMapHeader(b, 0)
	for _, o := range offs {
		c := uint32(1)
		if !valid {
			c = uint32(len(b) - (o + 5))
		}
		binary.BigEndian.PutUint32(b[o+1:], c)
	}
	return b
}

func recursiveAllocBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestRecursiveHint decodes messages nested 5000 levels deep whose every
// header claims what is left of the message. A reserve per level was paid
// 5000 times: about 17000 bytes per byte received for the slice, 4200 for
// the map. A recursive slice or map now starts empty (one element), so the
// cost follows the levels decoded, as for a valid message.
func TestRecursiveHint(t *testing.T) {
	const depth = 5000
	const maxPerByte = 100 // valid nesting: about 17.5 (slice) and 49 (map)
	for _, isMap := range []bool{false, true} {
		kind := "slice"
		if isMap {
			kind = "map"
		}
		for _, valid := range []bool{true, false} {
			msg := recursiveMessage(depth, isMap, valid)
			for _, method := range []string{"Unmarshal", "Decode"} {
				var err error
				n := recursiveAllocBytes(func() {
					switch {
					case isMap && method == "Unmarshal":
						var v RecMap
						_, err = v.UnmarshalMsg(msg)
					case isMap:
						var v RecMap
						err = v.DecodeMsg(msgp.NewReader(bytes.NewReader(msg)))
					case method == "Unmarshal":
						var v RecSlice
						_, err = v.UnmarshalMsg(msg)
					default:
						var v RecSlice
						err = v.DecodeMsg(msgp.NewReader(bytes.NewReader(msg)))
					}
				})
				if valid != (err == nil) {
					t.Fatalf("%s %s valid=%v: err %v", kind, method, valid, err)
				}
				perByte := float64(n) / float64(len(msg))
				t.Logf("%s %s valid=%v: %d bytes, %d allocated, %.1f per byte", kind, method, valid, len(msg), n, perByte)
				if perByte > maxPerByte {
					t.Errorf("%s %s valid=%v: %.1f bytes allocated per byte received, want at most %d", kind, method, valid, perByte, maxPerByte)
				}
			}
		}
	}
}

// TestRecursiveRoundTrip checks that recursive slices and maps that start
// with one element still decode whole: many children per level, several
// levels.
func TestRecursiveRoundTrip(t *testing.T) {
	children := []int{1500, 3, 2} // per level; the last level has none
	var buildSlice func(level int) RecSlice
	buildSlice = func(level int) RecSlice {
		v := RecSlice{}
		v.Pad[0] = int64(level)
		if level < len(children) {
			for range children[level] {
				v.Kids = append(v.Kids, buildSlice(level+1))
			}
		}
		return v
	}
	in := buildSlice(0)
	b, err := in.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	var out RecSlice
	if _, err = out.UnmarshalMsg(b); err != nil {
		t.Fatal(err)
	}
	var dec RecSlice
	if err = dec.DecodeMsg(msgp.NewReader(bytes.NewReader(b))); err != nil {
		t.Fatal(err)
	}
	for _, got := range []RecSlice{out, dec} {
		if len(got.Kids) != 1500 || len(got.Kids[0].Kids) != 3 || len(got.Kids[0].Kids[0].Kids) != 2 || got.Kids[1499].Kids[2].Kids[1].Pad[0] != 3 {
			t.Fatalf("slice tree decoded with %d / %d / %d children", len(got.Kids), len(got.Kids[0].Kids), len(got.Kids[0].Kids[0].Kids))
		}
	}

	m := RecMap{Name: "root", Kids: map[string]RecMap{}}
	for i := range 2000 {
		k := string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
		m.Kids[k] = RecMap{Name: k, Kids: map[string]RecMap{"leaf": {Name: "leaf"}}}
	}
	b, err = m.MarshalMsg(nil)
	if err != nil {
		t.Fatal(err)
	}
	var mout RecMap
	if _, err = mout.UnmarshalMsg(b); err != nil {
		t.Fatal(err)
	}
	if len(mout.Kids) != 2000 || mout.Kids["aaa"].Kids["leaf"].Name != "leaf" {
		t.Fatalf("map tree decoded with %d children", len(mout.Kids))
	}
}
