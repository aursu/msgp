package parse

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tinylib/msgp/gen"
)

const recursionSource = `package rec

type Leaf struct{ N int }

// Kids leads back to Tree: marked. Tags is a leaf map: not marked.
type Tree struct {
	Kids []Tree
	Tags map[string]string
}

// Kids leads back to Forest through its values: marked.
type Forest struct {
	Kids map[string]Forest
}

// A and B refer to each other through slices. B is small enough to be
// inlined into A, so A's decoder decodes B itself and calls A's again: the
// cycle of the generated code is A -> A, and the copy of B inside A is
// marked. B's own As calls A's decoder once per message: not marked.
type A struct{ Bs []B }
type B struct{ As []A }

// Node is recursive through a pointer; its slice of leaves does not lead
// back: not marked.
type Node struct {
	Next   *Node
	Leaves []Leaf
}

// Holder is not recursive itself: its slice of Tree keeps the usual limit.
type Holder struct {
	Trees []Tree
}
`

func TestMarkRecursive(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rec.go")
	if err := os.WriteFile(file, []byte(recursionSource), 0o600); err != nil {
		t.Fatal(err)
	}
	fs, err := File(file, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	field := func(typ, name string) gen.Elem {
		t.Helper()
		st, ok := fs.Identities[typ].(*gen.Struct)
		if !ok {
			t.Fatalf("%s: %T, want a struct", typ, fs.Identities[typ])
		}
		for _, f := range st.Fields {
			if f.FieldName == name {
				return f.FieldElem
			}
		}
		t.Fatalf("%s has no field %s", typ, name)
		return nil
	}
	recursive := func(el gen.Elem) bool {
		switch el := el.(type) {
		case *gen.Slice:
			return el.Recursive
		case *gen.Map:
			return el.Recursive
		}
		t.Fatalf("%T is neither a slice nor a map", el)
		return false
	}
	for _, c := range []struct {
		typ, field string
		want       bool
	}{
		{"Tree", "Kids", true},
		{"Tree", "Tags", false},
		{"Forest", "Kids", true},
		{"A", "Bs", true},
		{"B", "As", false},
		{"Node", "Leaves", false},
		{"Holder", "Trees", false},
	} {
		if got := recursive(field(c.typ, c.field)); got != c.want {
			t.Errorf("%s.%s: Recursive = %v, want %v", c.typ, c.field, got, c.want)
		}
	}
	// The copy of B inlined into A.Bs.
	inlined, ok := field("A", "Bs").(*gen.Slice).Els.(*gen.Struct)
	if !ok {
		t.Fatalf("A.Bs elements: %T, want B inlined as a struct", field("A", "Bs").(*gen.Slice).Els)
	}
	if as := inlined.Fields[0].FieldElem.(*gen.Slice); !as.Recursive {
		t.Errorf("A.Bs[].As: Recursive = false, want true")
	}
}
