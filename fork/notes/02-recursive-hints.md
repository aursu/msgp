# 02 — Recursive slices and maps reserve nothing on the word of a header

Date: 2026-12-07. Follow-up of note 01.

## What

- `parse/recursion.go` (new): after inlining, `markRecursive` finds the
  types of the file set that lead back to themselves through their fields,
  and marks every slice and map of theirs whose elements lead to such a
  type (`gen.Slice.Recursive`, `gen.Map.Recursive`).
- `gen/spec.go`: a marked slice starts with at most one element
  (`recursiveLimit`) and doubles as its elements decode
  (`rangeBlockGrow`, unchanged); a marked map is made without a size hint.
  Every other slice and map is generated as before: at most 1024 elements
  on the word of the header (`preallocLimit`), base types at their claimed
  length in `UnmarshalMsg` (note 01).

## Why

Note 01 bounds what one header reserves: 1024 elements. A recursive type
has a header per level, each read before the level's first element, so the
1024 is paid once per level. Measured on `aursu/v1.6.5` (`v1.6.5-aursu.2`),
media-gw, Go 1.27.4, messages nested 5000 levels deep whose every header
claims the bytes left (`_generated/recursive_test.go`):

| type | method | aursu.2, bytes allocated per byte | this change |
|---|---|---|---|
| `RecSlice` (`Kids []RecSlice`) | `UnmarshalMsg` | 16,974 (934 MB of 55 KB) | 17.5 |
| `RecSlice` | `DecodeMsg` | 16,978 | 21.9 |
| `RecMap` (`Kids map[string]RecMap`) | `UnmarshalMsg` | 4,181 (272 MB of 65 KB) | 19.7 |
| `RecMap` | `DecodeMsg` | 4,185 | 23.5 |

A valid message of the same nesting costs 17.5 (slice) and 49 (map).

A slice or map whose elements do not lead back is decoded whole before the
next field, so its reserve is paid once per message, as note 01 bounds it;
it is left as it is. Neither MinIO nor its other dependencies decode
recursive msgp types; madmin-go has some (its metrics), which reach the
server from peers as JSON.

### What "leads back" means

The marking follows the generated code: a reference by name is a call to
that type's methods, an inlined type is decoded in place. It runs after
inlining, so a cycle is what the generated methods call. For `A{Bs []B}`
and `B{As []A}`, `B` is inlined into `A`: `A`'s decoder decodes `B` itself
and calls `A`'s again, the copy of `B.As` inside `A` is marked, and `B`'s
own `As`, which calls `A`'s decoder once per message, is not.

## Alternatives rejected

Measured on 2026-12-04 (same messages, valid data of 10 to 50000 elements):

- **No hint for maps and a start of one element for every slice of
  structs (V5):** the same bound, but slower for every type, though only
  recursive ones need it: decoding slices of structs +26–42 % in time at 10
  elements and +12–36 % at 100–1000, maps of structs +6–22 %. MinIO decodes
  small slices of structs (parts, versions) on every read.
- **No map hint and a start of 16 for slices (V3):** maps bounded
  (about 20), slices still about 280 bytes per byte; +11–23 % on 100–1000
  elements.
- **A lower limit for all (64, 16):** lowers the constant, not the
  multiplication by depth (about 1100 and 280 for slices).
- **A byte budget per level (`unsafe.Sizeof`):** about 1070 and 5950, and
  an `unsafe` import in every generated file.

## Not covered

- A cycle through a type of another file or package: `msgp` parses one
  file, or one directory, per run. Such a type keeps the limit of 1024 per
  level.
- `msgp.ReadIntf` and the other runtime readers of `interface{}` values
  (nested arrays and maps of `any`) keep their own limit (`maxPreallocElements`).

## Tests

- `parse/recursion_test.go`: the marks for a slice and a map of the type
  itself, a leaf map in a recursive type (not marked), two types that refer
  to each other (the inlined copy marked, the caller not), a type recursive
  through a pointer with a leaf slice (not marked), and a slice of a
  recursive type in a type that is not recursive (not marked).
- `_generated/recursive_test.go`: the table above, at most 100 bytes per
  byte for both kinds and methods (fails on aursu.2); a tree of 1500, 3 and
  2 children per level, and a map of 2000 children, round-trip.
- The 68 other generated files of `_generated` and `msgp/defgen_test.go`
  are byte-identical to aursu.2's.

On media-gw: `go vet`, `go test ./...` and `./_generated` with Go 1.27.4
and 1.24.13 (the `tinygotest` package needs tinygo, which the build
server lacks), golangci-lint v2.15.0 (two `govet` notes on `reflect.Ptr` in
`msgp/write_bytes.go`, which this change does not touch).
