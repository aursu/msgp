package parse

import (
	"strings"

	"github.com/tinylib/msgp/gen"
)

// markRecursive marks the slices and maps through which a type of this file
// set leads back to itself (gen.Slice.Recursive, gen.Map.Recursive), so that
// their decoders reserve nothing on the word of their headers.
//
// A recursive message has a header per level, each read before the level's
// first element; a reserve of up to 1024 elements is then paid once per
// level, not once per message. A slice or map whose elements do not lead
// back is decoded whole before the next field, so its reserve is paid once,
// and it keeps the usual limit. Types that are not recursive are not
// changed at all.
//
// Only references between the types of this file set are seen: a cycle
// through a type declared in another file or package is not found.
func (fs *FileSet) markRecursive() {
	refs := make(map[string]map[string]bool, len(fs.Identities))
	for name, el := range fs.Identities {
		names := make(map[string]bool)
		collectIdents(el, names)
		refs[name] = names
	}
	recursive := make(map[string]bool)
	for name := range fs.Identities {
		if reachesItself(refs, name) {
			recursive[name] = true
		}
	}
	for name, el := range fs.Identities {
		if recursive[name] {
			markContainers(el, recursive)
		}
	}
}

// identName is the name of a referenced type as fs.Identities keys it:
// without the type arguments of a generic type.
func identName(typ string) string {
	if i := strings.IndexByte(typ, '['); i > 0 {
		return typ[:i]
	}
	return typ
}

// collectIdents adds to names every type that el refers to by name.
func collectIdents(el gen.Elem, names map[string]bool) {
	switch el := el.(type) {
	case *gen.BaseElem:
		if el.Value == gen.IDENT {
			names[identName(el.TypeName())] = true
		}
	case *gen.Struct:
		for i := range el.Fields {
			collectIdents(el.Fields[i].FieldElem, names)
		}
	case *gen.Array:
		collectIdents(el.Els, names)
	case *gen.Slice:
		collectIdents(el.Els, names)
	case *gen.Map:
		collectIdents(el.Value, names)
		if el.Key != nil {
			collectIdents(el.Key, names)
		}
	case *gen.Ptr:
		collectIdents(el.Value, names)
	}
}

// reachesItself reports whether start is reached again by following the
// references of refs from start.
func reachesItself(refs map[string]map[string]bool, start string) bool {
	seen := make(map[string]bool)
	stack := make([]string, 0, len(refs[start]))
	for n := range refs[start] {
		stack = append(stack, n)
	}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == start {
			return true
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		for m := range refs[n] {
			stack = append(stack, m)
		}
	}
	return false
}

// leadsToRecursive reports whether el refers by name to a recursive type.
func leadsToRecursive(el gen.Elem, recursive map[string]bool) bool {
	names := make(map[string]bool)
	collectIdents(el, names)
	for n := range names {
		if recursive[n] {
			return true
		}
	}
	return false
}

// markContainers sets Recursive on the slices and maps in el whose
// elements refer to a recursive type.
func markContainers(el gen.Elem, recursive map[string]bool) {
	switch el := el.(type) {
	case *gen.Struct:
		for i := range el.Fields {
			markContainers(el.Fields[i].FieldElem, recursive)
		}
	case *gen.Array:
		markContainers(el.Els, recursive)
	case *gen.Slice:
		if leadsToRecursive(el.Els, recursive) {
			el.Recursive = true
		}
		markContainers(el.Els, recursive)
	case *gen.Map:
		if leadsToRecursive(el.Value, recursive) {
			el.Recursive = true
		}
		markContainers(el.Value, recursive)
	case *gen.Ptr:
		markContainers(el.Value, recursive)
	}
}
