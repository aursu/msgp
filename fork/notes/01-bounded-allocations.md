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
     element takes at least one byte;
   - the generated code calls no builtin such as `min`: it is compiled in
     the user's package, which may declare its own (a `func min(a, b int)
     int` from before Go 1.21 broke the build of the first version).
2. **Runtime** (`msgp/read.go`), the stream `Reader`:
   - `ReadString`, `ReadStringAsBytes`, `ReadBytes`: up to `maxPrealloc`
     (1 MiB) the buffer is allocated at once, as before; a longer one
     grows, doubling, as the data arrives (`readFullGrow`), and ends
     exactly as long as the value;
   - `ReadBytesLimit`: the same, within its limit (a field tagged
     `limit=64MiB` allocated all 64 MiB on a 5-byte header, while a field
     without a limit allocated 1 MiB); `SetMaxElements` is now checked
     before the allocation, not after;
   - `ReadMapKeyPtr`, which every generated `DecodeMsg` of a struct uses
     for its field names: a key longer than the read buffer is read as
     it arrives into a buffer of its own. `fwd.Reader.Next` grew the
     buffer to the claimed length at once and kept it, so a 9-byte
     message took 4 GiB (aursu/minio decodes field names this way at 164
     places, peer RPC and on-disk metadata among them);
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

Dense slices of primitives pay more, since each element costs little to
decode and the growth is most of the work (medians of 10 runs, collector
on, 4 pinned CPUs):

| `[]int64` / `[]float64`, new destination | before | after |
|---|---|---|
| 1000 `int64`, `UnmarshalMsg` | 3.85 µs | 4.11 µs (+7 %) |
| 1000 `int64`, `DecodeMsg` | 5.50 µs | 5.72 µs (+4 %) |
| 100000 `int64`, `UnmarshalMsg` | 364 µs | 583 µs (+60 %) |
| 100000 `int64`, `DecodeMsg` | 600 µs | 849 µs (+42 %) |
| 100000 `float64`, `UnmarshalMsg` | 312 µs | 510 µs (+63 %) |
| 100000 `int64`, into a reused slice | 271 µs | 309 µs (+14 %) |

At 100000 elements: 0.8 MB in 1 allocation before, 1.8 MB in 8 after.
Narrowed in the second change below: `UnmarshalMsg` makes a slice of a
small base type at its claimed length again.

Strings and bin objects above 1 MiB grow too (`ReadBytes`, medians of 6):
1 MiB unchanged; 4 MiB 0.33 → 1.09 ms and 4.0 → 7.0 MiB allocated; 64 MiB
10.7 → 11.6 ms and 64 → 127 MiB.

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

Each of these allocates by a claim on `v1.6.5` as well; none is reached
by aursu/minio.

- Extensions: `ReadExtension` and `ReadExtensionRaw` peek the whole
  object, and `fwd.Reader.Peek` sizes its buffer by that length (another
  module). `ReadIntf` reaches them with no extension type registered: a
  10-byte `ext32` header took 4 GiB. aursu/minio has no extensions and no
  `any` fields.
- `msgp/setof`: its own generator (`msgp/setof/_gen`) makes sets by the
  array header; `dd ff ff ff ff` kills the process.
- Elements of a large fixed size: the cap is 1024 *elements*, so a slice
  of `[1048576]byte` allocates 1 GiB on a 3-byte header. A bound in
  bytes needs the element's size, which the generated code does not
  have without a runtime helper (see Alternatives). aursu/minio's
  largest fixed array is `[60]AccElem`.
- `msgp.Raw.DecodeMsg` copies the next object into a buffer of its
  claimed size.
- `CopyToJSON`: a string is read with `fwd.Reader.Next` by its claim
  (aursu/minio uses it only in `docs/debugging` tools).
- 32-bit platforms: a claim above 2^31 converts to a negative `int`.
  The generated code no longer panics on it (second change below),
  with one exception: `UnmarshalMsg` of a base slice whose claim times
  the element size exceeds the address space (on 386 at least 2^32/20
  `time.Time` in a message of that many bytes, 205 MiB) panics with
  `makeslice: len out of range`, as on `v1.6.5`; just below that size
  the process dies of out of memory, as it would for a valid message of
  that size. A guard would cost a second copy of each element body in
  the generated code, and an error there would refuse slices that do
  decode on 386 (400 million `int64`). The runtime still does where it converts a 32-bit length to `int` before
  comparing it with what is left, as on `v1.6.5`: `ReadMapKeyZC` and the
  other zero-copy string reads (`read_bytes.go`), `ReadIntfBytes` (map
  and array hints), `read.go`, `extension.go`, `json.go`; shown on 386 by
  a field name claiming 2^32-1 bytes in `UnmarshalMsg`. `readFullGrow`
  panics once 1 GiB has arrived. upstream's own suite fails on 386
  already (`FuzzReadBytes`), and CI runs amd64 only.
- Generated code of other modules gets the runtime part of this change,
  not the generator part, until it is regenerated. For aursu/minio that
  is `minio/zipindex` `v0.5.1` (`file_gen.go`). madmin-go is
  regenerated (corrected 2026-12-05, see Correction below).
- `ReadIntfBytes` and `ReadMapStrIntfBytes` already compare the count
  with the bytes left; their amplification is about 16 bytes per claimed
  array element and about 63 per claimed map entry.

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
  error under 4 MiB, through `ReadString`, `ReadStringAsBytes`,
  `ReadBytes`, `ReadBytesLimit`, `ReadMapKeyPtr` and `ReadIntf`; values
  around and above 1 MiB read whole, `ReadBytes` into a buffer of exactly
  their length; map keys of 1 byte to 1 MiB + 17 read whole without
  growing the read buffer; a 5120-element `ReadIntf` array.
- `_generated/prealloc_test.go` also decodes a struct whose field name
  claims 2^32-1 bytes.
- A package that declares its own `func min(a, b int) int` builds with
  the generated code.
- Mutations caught: `ReadMapKeyPtr` through `Next` again (4 GiB for 8
  bytes, the buffer grown to a 4096-byte key, 4 GiB for the 9-byte field
  name); `ReadBytesLimit` allocating by the claim again.
- On `v1.6.5` the same tests allocate 4 295 004 584 bytes for an 8-byte
  message and are killed at a 2 GiB limit.
- `go test ./... ./_generated` passes, also under `-race` for `msgp` and
  `_generated`; `tinygotest` needs TinyGo and was not run.

## Review (2026-12-04)

A review of this PR, checked claim by claim against the code, and every
claim about behaviour reproduced on `v1.6.5` and on this branch (Go
1.27.4, 2 GiB container; 386 binaries for the 32-bit claims).

**Changed:**

- **The builtin `min` in generated code** broke packages with a `min` of
  their own: replaced by `if`/`else`, same capacities.
- **`ReadBytesLimit`** still allocated by the claim within its limit.
- **`TestReaderClaims`** joined cases and inputs by a string key; a
  mistyped key read nothing and passed (shown on `v1.6.5`). One list now,
  and a case without a header fails.
- **The `readFullGrow` comment** said at most twice the bytes received
  are allocated: the last buffer is; all of them together stay under four
  times, and three times are live during a copy.
- The process-wide allocation counters of the tests are marked as
  unsafe for parallel tests.

**Found while checking it:** `ReadMapKeyPtr` (field names) allocated by
the claim through `fwd.Reader.Next` — the most common path of all, and
not in the review. Fixed, see What.

**Not changed:**

- **"`ReadMapStrIntf` and the map branch of `ReadIntf` allocate by the
  header":** they make the map without a size hint.
- **A stricter bytes-left check for maps** (two bytes per entry): it
  only decides how early the error comes; the size hint is capped at
  1024 anyway.
- **"The error context changes from `Elems[1]` to `Elems`":**
  `ErrShortBytes` carries no context (`WrapError` returns it bare); the
  text is the same before and after.
- **`for b.Loop()` and range over int need Go 1.24:** `go.mod` already
  says `go 1.24`, and CI runs 1.24–1.26.
- `setof`, large fixed-size elements, `msgp.Raw`, 32-bit: present on
  `v1.6.5`, listed under Not covered.
- The cost on dense primitives was real and is in Cost now; its cause is
  the growth, not lost bounds-check elimination (the element check is
  there on `v1.6.5` too; one more slice check per element).

## Second change (2026-12-04)

From the review of aursu/minio #140, measured there and here.

**What:**

- **The capacity check of a reused slice compares in `uint64`**
  (`resizeSlice`, `resizeSliceNoNil`): on a 32-bit platform `int` of a
  claim above 2^31 is negative, so a slice of no capacity passed the
  check and was resliced to the claim: `DecodeMsg` of a slice panicked on
  a 5-byte header, as on `v1.6.5`. On 386, `TestPreallocClaims` now
  passes every slice and map case; it stops at the field name, in the
  runtime (Not covered).
- **`UnmarshalMsg` makes a slice of a small base type at its claimed
  length at once** (`smallBase`, `resizeSliceFull`): numbers, `bool`,
  `string`, `[]byte`, `time.Time`, `time.Duration`, `json.Number`,
  `interface{}` and the atomic types, not shims, extensions or
  marshalers, whose size is not known. A shim counts whichever of its
  two functions it names: `using:/fromBase` leaves the first empty, and
  without that check a shim of a 32 KiB type allocated 655 MB for a
  20 KB message (from the review of this PR). The bytes-left check comes
  first and the message is in memory, so the slice is bounded by the
  bytes received: 24 bytes per byte for the largest (`time.Time`, the
  `[]byte` element of a `[][]byte`), plus the allocator's rounding
  (measured: up to 29.8 bytes per byte at 1366 elements, 24.01 at
  2^20+1). That bound is the slice's own buffer: the elements allocate
  what they hold, as before (`[]interface{}` of empty maps: 64 bytes per
  byte, as on `v1.6.5`; 80 on `v1.6.5-aursu.1`). After an error the
  slice keeps its claimed length, as on `v1.6.5` (1024 on
  `v1.6.5-aursu.1`). Slices of other types, and every `DecodeMsg`, grow
  as before.

**Measured** (media-gw, golang:1.27.4, `UnmarshalMsg` of `[]int` into a
new destination, `v1.6.5-aursu.1` → this change):

| elements | time | allocations |
|---|---|---|
| 1000 | 4.11 → 4.10 µs | 1 → 1 |
| 5000 | 26.0 → 18.4 µs | 4 → 1 |
| 100000 | 543 → 369 µs | 8 → 1 |

369 µs is what `v1.6.5` took (364 µs, Cost). In aursu/minio this is the
xl.meta of an object of more than 1024 parts (aursu/minio note 93).

Into a reused slice (100000 `int`), the +14 % of Cost came back to the
time of `v1.6.5` in three of four layouts measured (272 or 295 µs; the
fourth stays at +9 %, a layout effect: its loop matches upstream's but
for one hoisted load). What goes away is the compare of the index with
the length at every element; the bounds check of the element store is
there in all three versions.

**Not done:** slicing to the new capacity at once in the growth loop,
proposed by the same review: measured in aursu/minio, no gain (54.2
against 54.4 µs for 10000 `int64`); the cost is the allocations and
copies of the growth.

**Tests:** `TestPreallocUnmarshalBaseOnce` (two slices of 5000 base
elements, two allocations; eight on `v1.6.5-aursu.1`);
`TestPreallocUnmarshalBaseBound` (2^20+1 `time.Time` claimed within as
many bytes allocate at most 24 bytes per byte plus 64 KiB); `TestSmallBase`
(`gen`: shims with either function, extensions and marshalers are not
made at once; fails without the `ShimFromBase` check);
`TestPreallocClaims` on 386 (panicked on the first slice case on
`v1.6.5-aursu.1`; the 386 build of the tests needed the benchmark's
constant to fit an `int`); `BenchmarkPreallocUnmarshalInts`. `go test ./... ./_generated` passes;
`tinygotest` needs TinyGo and was not run.

The review of this PR, checked claim by claim and measured on media-gw
(Go 1.27.4, amd64 and 386): the shim hole and the 386 build of the tests
were fixed here; the bound, the 32-bit exception, the reused-slice
result and the length after an error are written above. Not changed:
the asymmetry of `resizeSliceFull`, which tests `allownil` inside while
`resizeSlice` and `resizeSliceNoNil` leave it to the caller (one caller,
one place to read); slices of fixed-size arrays (`[][32]byte`) keep the
growth, since `[N]byte` is an array element, not a base type, and none
is decoded at length in aursu/minio.

## Correction (2026-12-05)

Not covered said that madmin-go, minio/pkg and kms-go are modules with
generated code that aursu/minio uses, and that madmin-go gets only the
runtime part until it is regenerated. Checked against aursu/minio's
`go.mod` and the module sources (Go module cache, golang:1.27.4):

- **madmin-go is regenerated**: aursu/minio-madmin-go `v3.0.110-aursu.1`
  (its #1) is generated with `v1.6.5-aursu.2`, and aursu/minio replaces
  `github.com/minio/madmin-go/v3` with it.
- **minio/pkg `v3.1.3` and kms-go have no generated code**: no
  `*_gen.go`. minio/pkg imports `msgp` only in `xtime/time.go`, by hand,
  for a `Duration` read as one `int64`; kms-go (`kes` `v0.3.1`, `kms`
  `v0.6.0`) does not import it.
- **minio/zipindex `v0.5.1` has generated code and is not regenerated**:
  `file_gen.go` makes its slices and maps by the header. aursu/minio
  decodes with it the zip index it keeps in the metadata of a zip object
  (`cmd/s3-zip-handlers.go`).

