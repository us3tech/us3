# Spike: ZIP container and AES layer

Tests US3 [section 4](../spec/US3-SPEC.en.md) — the layout that until now
was only computed on paper: the constant `zipSize = fileSize + 284`, the
field layout per WinZip AE-2, random access, and the promise that a
standard tool opens the file with the derived password.

Not production code. Its own Go module, so it doesn't touch the main
project.

```sh
go test -v .          # everything, including the 7-Zip counter-check
```

The counter-check skips itself if no `7zz`/`7z` is found.

## What's proven

| Claim | Result |
|---|---|
| Sections add up to 284, `DATA_START` = 89 | ✅ |
| `zipSize = fileSize + 284` for 0 … 100,000 bytes | ✅ exact |
| Field layout: method 99, CRC-32 = 0, AE-2, AES-256, STORE | ✅ |
| Extra field order ZIP64 → AES, name exactly 10 bytes | ✅ |
| Random access from any offset | ✅ even across AES block boundaries |
| Two runs produce bit-identical streams | ✅ even with chunked writes |
| Spec §10 numbers (4,699,980,060 bytes, 12,240 segments) | ✅ |
| **7-Zip: integrity test** | ✅ "Everything is Ok" (checks the AE-2 HMAC too) |
| **7-Zip: metadata** | ✅ `stream.mkv`, `AES-256 Store`, `Encrypted = +` |
| **7-Zip: unpacked content** | ✅ bit-identical to the original |
| **7-Zip: wrong password** | ✅ rejected |
| Still valid when assembled from segments | ✅ |
| Reader path: range → segments → decrypt | ✅ last byte fetches 1 of 8 segments |
| `Reader.ReadAt` over 400 random ranges | ✅ |
| Only needed segments get fetched | ✅ last byte: 1 of 27 |
| Header and trailer derivable from the token | ✅ 274 of 284 overhead bytes |
| `http.ServeContent` with range requests | ✅ 206 Partial Content, bytes match |

**So section 4 holds.** The stream can be produced while streaming, is readable
at random, and at the same time a valid 7-Zip file.

## The reader

`Reader.ReadAt(p, videoOffset)` satisfies `io.ReaderAt` and returns
arbitrary excerpts of the **video** (plaintext). It converts the range into
segment indices, fetches only the articles it actually needs, keeps the
last 16 in a cache, and decrypts starting at the absolute ciphertext
offset.

```go
l, _ := NewLayout(password, salt, fileSize, "mkv")
r := NewReader(l, blockLen, func(i int) ([]byte, error) { /* NNTP fetch */ })

buf := make([]byte, 654_321)
r.ReadAt(buf, 1_234_567) // video bytes, not ZIP bytes

http.ServeContent(w, req, "stream.mkv", time.Time{}, r.SectionReader())
```

The last line is enough for a streaming server: `http.ServeContent`
handles range requests itself and calls `ReadAt` accordingly.

### The header is never read — and still reconstructible

During streaming, the ZIP header never comes up: the reader jumps straight
to `89 + v` and skips it. At the same time, it's **fully derivable**, since
it depends only on file size, extension, and salt — all in the token.

`Layout.Header()` returns the first 89 bytes, `Layout.Trailer()` the last
185. Together that's **274 of the 284 overhead bytes**; the only part not
derivable is the 10-byte HMAC, because it covers the entire ciphertext.

Practical benefit: if segment 0 is lost and PAR2 doesn't suffice, its
header can be replaced locally — only the ciphertext portion needs to be
sourced. Spec §8 has been amended with this possibility.

## Finding: timestamps had to be fixed

§4.1 described the layout but said nothing about the DOS timestamp — even
though §9.1 rule 2 requires that a repaired segment be reposted
**bit-identically**. With the current time in the header, that would have
been impossible.

Fixed now at 1980-01-01 00:00 (date `0x0021`, time `0x0000`); 7-Zip shows
this as the modification date. The spec has been amended in both versions.

## What the spike doesn't do

yEnc, NNTP, PAR2, token derivation. Password and salt come fixed from the
golden vectors in Spec §10; the interplay with the derivation is covered by
`spike/msgidprobe`.

The AE-2 trailer is generated on write, but deliberately not checked while
streaming (§4.2) — there, the yEnc CRC32 secures the segments. It was
checked here by 7-Zip during the integrity test.
