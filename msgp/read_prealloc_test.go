package msgp

import (
	"bytes"
	"errors"
	"io"
	"runtime"
	"testing"
)

// allocatedBytes returns the bytes allocated while f runs. It reads the
// counters of the whole process: a test that uses it must not run in
// parallel with others.
func allocatedBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A str32, bin32 or array32 header that claims 2^32-1, with a few bytes
// behind it, is refused without allocating for the claim. Each case
// carries its own input: an empty one would end at once and pass.
func TestReaderClaims(t *testing.T) {
	const claim = 0xffffffff
	str := append([]byte{mstr32, 0xff, 0xff, 0xff, 0xff}, "abc"...)
	bin := append([]byte{mbin32, 0xff, 0xff, 0xff, 0xff}, "abc"...)
	arr := AppendArrayHeader(nil, claim)
	cases := []struct {
		name  string
		input []byte
		read  func(r *Reader) error
	}{
		{"ReadString", str, func(r *Reader) error { _, err := r.ReadString(); return err }},
		{"ReadStringAsBytes", str, func(r *Reader) error { _, err := r.ReadStringAsBytes(nil); return err }},
		{"ReadBytes", bin, func(r *Reader) error { _, err := r.ReadBytes(nil); return err }},
		{"ReadBytesLimit", bin, func(r *Reader) error { _, err := r.ReadBytesLimit(nil, claim); return err }},
		{"ReadMapKeyPtr", str, func(r *Reader) error { _, err := r.ReadMapKeyPtr(); return err }},
		{"ReadIntf string", str, func(r *Reader) error { _, err := r.ReadIntf(); return err }},
		{"ReadIntf array", arr, func(r *Reader) error { _, err := r.ReadIntf(); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.input) < 5 {
				t.Fatal("no header to read")
			}
			var err error
			n := allocatedBytes(func() { err = tc.read(NewReader(bytes.NewReader(tc.input))) })
			if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
				t.Errorf("error %v, want an end of input", err)
			}
			if n > 4*maxPrealloc {
				t.Errorf("allocated %d bytes for a claim of 4 GiB in %d bytes", n, len(tc.input))
			}
		})
	}
}

// Map keys longer than the read buffer are read whole, and the buffer
// does not grow to them; shorter ones still come from the buffer.
func TestReaderLongMapKeys(t *testing.T) {
	for _, size := range []int{1, 100, 4096, 4097, maxPrealloc + 17} {
		want := bytes.Repeat([]byte{'k'}, size)
		var buf bytes.Buffer
		w := NewWriter(&buf)
		for range 2 {
			if err := w.WriteStringFromBytes(want); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		r := NewReader(&buf)
		bufSize := r.BufferSize()
		for i := range 2 {
			key, err := r.ReadMapKeyPtr()
			if err != nil || !bytes.Equal(key, want) {
				t.Fatalf("key %d of %d bytes: %v, got %d bytes", i, size, err, len(key))
			}
		}
		if r.BufferSize() != bufSize {
			t.Fatalf("a %d-byte key grew the buffer from %d to %d bytes", size, bufSize, r.BufferSize())
		}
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
