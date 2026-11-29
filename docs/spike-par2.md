# Spike: PAR2 in one pass

Backs up the assumptions that [US3 section 7](../spec/US3-SPEC.en.md) and
the PAR2 work build on. Not production
code — its own Go module, so it doesn't touch the main project.

```sh
go test -v .          # all proofs, ~1.5 s
go test -short .      # without throughput measurement and independent verification
```

The last test builds `gopar/cmd/par` itself and runs a full pass with it:
generate stream → verify → destroy two blocks → repair → check for bit
equality. If the build fails, it's skipped rather than failing.

## What's in here

| File | Contents |
|---|---|
| `par2.go` | geometry (Spec §7.1/7.4), constants, packet serialization, one-pass encoder |
| `legacy.go` | splitting the stream into index and volume files for export (Spec §8.7) |
| `par2_test.go` | the proofs without an external tool |
| `verify_test.go` | end to end against an independent PAR2 implementation |
| `bench_test.go` | throughput serial / parallel / with cache chunking |

## What it doesn't do

ZIP container, encryption, yEnc, NNTP, message ID derivation. The input
stream here is an arbitrary byte stream; whether it's an AES-CTR ZIP
doesn't matter to PAR2.

## Limits of the claim

`gopar` supplies both the GF(2¹⁶) arithmetic of this spike and the
counter-check. Independently verified are therefore packet layout,
recovery set ID, file ID, slice checksums, constant assignment, and the
repair path — not the GF multiplication itself. A run against par2cmdline
(C++) is still missing for that.

Streams tested are small (up to 163 KB). The effort and memory calculation
for real-world geometries is extrapolated, not measured against an actual
file.

`TestLeverageComparison` measures GF throughput and extrapolates to the spec
geometry. On darwin/arm64 with ten cores: serial 3.1 GB/s, parallel
15.6 GB/s, with cache chunking 17.4 GB/s — we're compute-bound, not
memory-bound.
