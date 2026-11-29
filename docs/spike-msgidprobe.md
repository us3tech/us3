# Spike: proof-of-concept for deterministic message IDs

Tests the riskiest assumption of US3: that message IDs can be **computed
ahead of time from the token** and that articles are findable purely
through them — without an NZB, without an indexer, without knowing the
newsgroup.

Not production code. Its own Go module, so it doesn't touch the main
project.

## Two halves

**Computational** (`us3token.go`, no network): parse the token, form `K`,
derive password, salt, and message IDs per Spec §1–3. Checked against the
golden vectors from Spec §10.

```sh
go test -v .
```

**Against the real server** (`nntp.go`, `main.go`, `readprobe.go`):

```sh
# Read side — harmless, nothing gets written
US3_ACCESS=user:password NNTP_HOST=news.example.net go run . -group alt.test -read

# Connection test, shows the article without sending it
US3_ACCESS=user:password NNTP_HOST=news.example.net go run . -group alt.test

# Full proof-of-concept: post on post., fetch on news.
US3_ACCESS=user:password go run . \
    -host post.example.net -readhost news.example.net -group alt.test \
    -post -from "us3 probe <probe@example.invalid>"
```

Some providers split the roles: `post.example.net` accepts articles,
`news.example.net` serves them and rejects any posting. The proof-of-concept therefore posts
on one host and fetches on the other — the way it will run later too.

Without `-post`, nothing gets sent. A posted article propagates to other
peers and practically cannot be taken back.

Credentials come from `US3_ACCESS` (format `user:password`) or from
`NNTP_USER`/`NNTP_PASS`, in the environment (say, through a secret manager). The username is masked
in the output, the password never logged.

## Status

| Question | Result |
|---|---|
| Derivation reproduces the spec vectors | ✅ token, CRC, password, salt, all 5 message IDs |
| 13,713 IDs collision-free | ✅ |
| Fetch by message ID alone, without `GROUP` | ✅ STAT 24 ms, ARTICLE 47 ms |
| Unknown ID cleanly rejected (430) | ✅ |
| Server keeps our own message ID | ✅ no substitution |
| Made-up domain part accepted | ✅ `@p7dl3ak7.org` doesn't exist |
| Article findable on the read server | ✅ within 4 s |
| Payload unchanged | ✅ checksum matches |
| Duplicate is rejected (basis for §6) | ✅ `441 Message-ID is not unique` |

**So the core assumption of US3 holds.** Deterministically derived message
IDs with a freely invented domain are accepted, persist, and are retrievable
blind; a repost under the same ID fails, which is what the generation logic
from §6 builds on.

## Side finding

The base64 part of the token has to be checked for canonicity: 55 bytes are
440 bits, 74 base64 characters carry 444. The four surplus bits aren't
covered by the CRC, which means 16 different end characters yield the same
token. Spec §1.1 has been amended accordingly, and `ParseToken` checks it.
