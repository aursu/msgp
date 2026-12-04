# 01 — decoders allocate as the data arrives, not by the header

Date: 2026-12-04. Base: upstream `v1.6.5` (`c3ec6a5`), branch
`aursu/v1.6.5`. For aursu/minio (its note 93).

## What

A MessagePack array, map, string and bin object starts with a header that
states its size: the sender's claim, up to 2^32-1, read before any of the
data. Generated decoders and the stream `Reader` allocated by that claim.

1. **Generator** (`gen/spec.go`, `gen/decode.go`, `gen/unmarshal.go`), for
   `DecodeMsg` and `UnmarshalMsg`:
   - a new slice is made of at most `preallocLimit` (1024) elements and
     grows as elements decode (`rangeBlockGrow`): a full slice doubles,
     not beyond the claim; an existing slice that is large enough is
     reused as before;
   - a new map gets a size hint of at most 1024;
   - `UnmarshalMsg` refuses a slice or map header that claims more
     elements than there are bytes left (`msgp.ErrShortBytes`): every
     element takes at least one byte.
2. **Runtime** (`msgp/read.go`), the stream `Reader`:
   - `ReadString`, `ReadStringAsBytes`, `ReadBytes`: up to `maxPrealloc`
     (1 MiB) the buffer is allocated at once, as before; a longer one
     grows, doubling, as the data arrives (`readFullGrow`), and ends
     exactly as long as the value;
   - `ReadIntf`: an array is made with a capacity of at most 1024 and
     appended to.

Valid messages decode as before; no limit is imposed on any size.

## Why

Measured on aursu/minio `a036c9000` (its probe, one decode per process,
container limit 2 GiB), each message a few dozen bytes:

| message | result |
|---|---|
| grid `WriteMetadata` parameters, a map header claiming 2^32-1 | killed (out of memory) |
| `FileInfoVersions`, a slice-of-structs header claiming 2^32-1 | killed |
| one `str32` header claiming 4 GiB, stream | 78 MiB, error: harmless once |
| the same four times in a row, a collection in between | **killed** |
| the same 64 times in parallel | **killed** |

A fresh 4 GiB buffer is only address space; the runtime zeroes a buffer
whenever it reuses memory, so the second such request touches it all.

The `Reader`'s own limits (`SetMaxElements`, `SetMaxStringLength`) are
off by default and are not checked on array and map headers; the
generator's `limit` tags and `//msgp:limit` refuse larger sizes on
encoding too, and need a correct number for every field.

## Cost

Nothing changes up to 1024 elements or 1 MiB. Above, a slice grows by
doubling: measured with 264-byte elements, collector off, the steady
runs:

| elements | `UnmarshalMsg` | `DecodeMsg` | allocated |
|---|---|---|---|
| 100, 1000 | unchanged | unchanged | unchanged |
| 5000 | 0.70 → 0.89 ms (+27 %) | 1.25 → 1.44 ms (+16 %) | 1.6 → 3.7 MB |
| 50000 | 7.1 → 9.1 ms (+28 %) | 12.5 → 14.5 ms (+16 %) | 16 → 35 MB |

A first version grew with `append`, which lengthens a large slice by a
quarter at a time: 4.4 times the allocations at 50000 elements, twice the
time. Doubling, capped at the claim, halves that.

## Alternatives rejected

- **Limits (`limit=N`, `//msgp:limit`)**: see Why.
- **Refuse by the bytes left alone** (`UnmarshalMsg`): a count of N
  reserves N × the element size, hundreds of bytes for a struct, from N
  bytes; and a stream has no bytes left to compare with.
- **A runtime helper for the generated code** (a preallocation bound in
  bytes, by the element's size): it would tie generated code to this
  runtime; the generated code stays self-contained.
- **An identifier for the grown slice**: generated names are numbered, and
  one more renames every later one in every regenerated file.

## Not covered

- Extensions: `ReadExtension` and `ReadExtensionRaw` peek the whole
  object, and `fwd.Reader.Peek` sizes its buffer by that length (another
  module). aursu/minio has no extensions.
- `ReadIntfBytes` and `ReadMapStrIntfBytes` already compare the count
  with the bytes left; their amplification is 16 bytes per claimed
  element.

## Tests

- `_generated/prealloc_test.go` (types in `prealloc.go`): headers
  claiming 2^32-1 for slices of structs and strings, an `allownil` slice,
  a nested slice, maps, a slice in a tuple — `UnmarshalMsg` returns
  `ErrShortBytes`, `DecodeMsg` an error, each allocating under 4 MiB; a
  claim within the bytes left does not allocate by the element size;
  5000-element slices and maps decode whole into nil, short and long
  destinations.
- `msgp/read_prealloc_test.go`: `str32`, `bin32` and array headers
  claiming 2^32-1 with three bytes behind them end with an end-of-input
  error under 4 MiB; values around and above 1 MiB read whole, `ReadBytes`
  into a buffer of exactly their length; a 5120-element `ReadIntf` array.
- On `v1.6.5` the same tests allocate 4 295 004 584 bytes for an 8-byte
  message and are killed at a 2 GiB limit.
- `go test ./... ./_generated` passes, also under `-race` for `msgp` and
  `_generated`; `tinygotest` needs TinyGo and was not run.
