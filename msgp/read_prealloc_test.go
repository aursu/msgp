package msgp

import (
	"bytes"
	"errors"
	"io"
	"runtime"
	"testing"
)

func allocatedBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A str32, bin32 or array32 header that claims 2^32-1, with a few bytes
// behind it, is refused without allocating for the claim.
func TestReaderClaims(t *testing.T) {
	const claim = 0xffffffff
	str := append([]byte{mstr32, 0xff, 0xff, 0xff, 0xff}, "abc"...)
	bin := append([]byte{mbin32, 0xff, 0xff, 0xff, 0xff}, "abc"...)
	arr := AppendArrayHeader(nil, claim)
	cases := map[string]func(r *Reader) error{
		"ReadString":        func(r *Reader) error { _, err := r.ReadString(); return err },
		"ReadStringAsBytes": func(r *Reader) error { _, err := r.ReadStringAsBytes(nil); return err },
		"ReadBytes":         func(r *Reader) error { _, err := r.ReadBytes(nil); return err },
		"ReadIntf string":   func(r *Reader) error { _, err := r.ReadIntf(); return err },
		"ReadIntf array":    func(r *Reader) error { _, err := r.ReadIntf(); return err },
	}
	inputs := map[string][]byte{"ReadString": str, "ReadStringAsBytes": str, "ReadBytes": bin, "ReadIntf string": str, "ReadIntf array": arr}
	for name, read := range cases {
		t.Run(name, func(t *testing.T) {
			var err error
			n := allocatedBytes(func() { err = read(NewReader(bytes.NewReader(inputs[name]))) })
			if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
				t.Errorf("error %v, want an end of input", err)
			}
			if n > 4*maxPrealloc {
				t.Errorf("allocated %d bytes for a claim of 4 GiB in %d bytes", n, len(inputs[name]))
			}
		})
	}
}

// Strings and bin objects longer than maxPrealloc are read whole, into a
// buffer of exactly their length.
func TestReaderLargeValues(t *testing.T) {
	for _, size := range []int{0, 1, maxPrealloc - 1, maxPrealloc, maxPrealloc + 1, 3*maxPrealloc + 17} {
		want := make([]byte, size)
		for i := range want {
			want[i] = byte(i * 7)
		}
		var buf bytes.Buffer
		w := NewWriter(&buf)
		if err := w.WriteString(string(want)); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteBytes(want); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteString(string(want)); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		r := NewReader(&buf)
		s, err := r.ReadString()
		if err != nil || s != string(want) {
			t.Fatalf("ReadString of %d bytes: %v", size, err)
		}
		b, err := r.ReadBytes(nil)
		if err != nil || !bytes.Equal(b, want) || cap(b) != len(b) {
			t.Fatalf("ReadBytes of %d bytes: %v, len %d cap %d", size, err, len(b), cap(b))
		}
		b, err = r.ReadStringAsBytes(nil)
		if err != nil || !bytes.Equal(b, want) {
			t.Fatalf("ReadStringAsBytes of %d bytes: %v", size, err)
		}
	}
}

// ReadIntf decodes an array longer than maxPreallocElements whole.
func TestReaderLargeIntfArray(t *testing.T) {
	const n = 5 * maxPreallocElements
	b := AppendArrayHeader(nil, n)
	for i := range n {
		b = AppendInt(b, i)
	}
	v, err := NewReader(bytes.NewReader(b)).ReadIntf()
	if err != nil {
		t.Fatal(err)
	}
	arr, ok := v.([]any)
	if !ok || len(arr) != n || arr[n-1] != int64(n-1) {
		t.Fatalf("got %T of %d elements", v, len(arr))
	}
}
