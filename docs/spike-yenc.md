# Spike: yEnc

Tests US3 [section 5](../spec/US3-SPEC.en.md) — the encoding between the ZIP
stream and the NNTP article. Not production code, its own Go module.

```sh
go test -v .                                        # without network
US3_TEST_ACCESS=user:password US3_TEST_POST_HOST=post.example.net \
  US3_TEST_READ_HOST=news.example.net go test -v .   # with Usenet counter-check
go test -short .                                    # without the slow probe
```

## What this is really about

yEnc is trivial — except for one thing: escaping. If a single dot slips to
the start of a line, NNTP dot-stuffing turns it into two, and the article is
destroyed. Such bugs only show up for certain byte values at certain line
positions and stay invisible in superficial tests.

That's why the weight here is on completeness: escaped are not just the
four standard cases (NUL, LF, CR, `=`), but also `.`, TAB, and space at the
start of a line, plus TAB and space at the end of a line.

## What's proven

| Claim | Result |
|---|---|
| Roundtrip across all 256 byte values | ✅ individually, as line filler, and across line boundaries |
| No `.`, whitespace, or NUL at a dangerous position | ✅ every byte × every line position checked |
| CR/LF only as line separators | ✅ |
| Line length respected | ✅ overrun only for unsplit escape pairs |
| Markers `=ybegin`/`=ypart`/`=yend` | ✅ values set and read back correctly |
| Corruption is detected | ✅ altered byte, missing line, truncation |
| Tolerance toward servers | ✅ plain LF, preamble before `=ybegin` |
| 300 random sizes and contents | ✅ |
| **Roundtrip through the real Usenet** | ✅ posted, fetched back, bit-identical |

The last line is the only counter-check available — no yEnc tool is
installed locally. The test article deliberately contains malicious data:
every byte at every line position, plus clusters of `0xD6`, which becomes
NUL after the shift by 42. Posted via a posting host and fetched back via
a reading host, it arrived unchanged.

## Finding: the article size is not `blockLen`

`blockSize` is defined as the payload **before** encoding. Measured:

| Content | 384,000 bytes become | Overhead |
|---|---:|---:|
| Random data (like our ciphertext) | 396,312 | +3.2% |
| Zero bytes only | 390,127 | +1.6% |
| Worst case (all `0xD6`) | 780,127 | +103.2% |

At `blockSize` = 1000, that comes to roughly 1,057,000 bytes per article —
more than the 1 MiB limit some providers enforce. Spec §5 has been amended
with this calculation and the recommendation `blockSize` ≤ 990.

The worst case can practically not occur with AES-CTR output, but it's why
an uploader should measure the encoded size rather than estimate it.

## Open

Whether a **third-party** decoder (SABnzbd, NZBGet) reads the output hasn't
been checked — no tool for that is available locally. All that's proven is
that the transport passes it through unchanged and our own decoder recovers
it.

The filename in `=ybegin` is a parameter here. Spec §5 recommends a random
short string; for traceable reposts, a derivation from the token would make
more sense. Uncritical, since the reader doesn't evaluate the name.
