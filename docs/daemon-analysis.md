# Analysis: pmpwrk as a service

Analysis from 2026-09-07, decisions from 2026-09-10 (section 8). Five
extensions are planned: WebUI, a watched inbox directory, resume after a
crash, pre-/post-scripts in the style of NZBGet, Prometheus.

## 1. PAR2 holds recovery% of the file size in RAM

`internal/shared/par2/par2.go:182` names it outright. Because `nBlocks` is
capped at 4,096 (`DefaultTargetBlocks`), it isn't the block count that grows
but the block size — the memory requirement is therefore simply
`recovery% × file size`.

| File | M | PAR2 block | Parity | RAM | Articles at 375 KiB |
|---|---|---|---|---|---|
| 3 MB | 1 | 0.4 MB | 1 | 0.3 MB | 8 |
| 1 GB | 1 | 0.4 MB | 261 | 0.1 GB | 2,605 |
| 20 GB | 13 | 5.0 MB | 401 | 2.0 GB | 52,084 |
| 100 GB | 64 | 24.6 MB | 407 | 10.0 GB | 260,417 |
| 300 GB | 191 | 73.3 MB | 410 | 30.1 GB | 781,250 |

This couldn't have shown up with the 3 MB proof. For an inbox directory that
accepts large files unattended, it's the blocker: automatic upload would
mean automatic OOM. The recovery blocks are accumulated sequentially and
read only at the end — spilling to disk would be possible, but collides with
"nothing touches disk." Open.

## 2. Resume is structurally already there

`upload.Options.OnlySegments`/`OnlyPAR2` exist for `repost`. Resume is the
same mechanism with **gen 0** instead of gen 1 — the missing segments were,
after all, never posted. The determinism from Spec §6/§9.1 carries this.

Catches:

- The stream is sequential: the source gets read and AES-computed all over
  again. No network involved, but ~10 min of disk I/O at 100 GB. AES-CTR
  would be seekable, HMAC-SHA1 is not — but a mid-stream repost doesn't need
  the trailer anyway. Feasible, not urgent.
- PAR2 is not resumable: if a PAR2 article is missing, the whole GF(2¹⁶)
  computation runs again. Checkpointing would mean writing out the 10 GB
  from point 1.
- **Duplicate window:** if the process dies between POST and writing state,
  the restart posts the same segment under gen 0 again → 441 → today a hard
  error (`nntp.go:197` → `upload.go:328`) that aborts the upload. "Already
  there" has to become a success; `Post` needs a typed error with a code for
  that instead of a formatted string.

## 3. The break: from a tool to a service

Four of the five features assume a long-lived process. What's missing isn't
code at the edges but a concept at the center: **the job** — source file,
token, state, progress, history. Watch creates jobs, the WebUI controls
them, the state store persists them, Prometheus counts them, the scripts
wrap around them. Without this model, every feature becomes an island.

## 4. What doesn't hold up in continuous operation

> **Done as of 2026-09-10**, except
> for the connections: each run still opens them fresh. A persistent
> connection pool comes with the service.

Uncritical for a CLI, critical for a service:

| Finding | Location | Consequence |
|---|---|---|
| No `context.Context` | `upload.go:67`, `health.go` | no cancellation, no timeout, no clean SIGTERM |
| No retry, no reconnect | `upload.go:328` | a network error at article 150,000 kills the run |
| Possible deadlock | `upload.go:352-360` | `submit` checks `p.err`, then blocks on `p.jobs <- j`; if all workers die in between and the buffer is full, the process hangs |
| Progress without identity | `upload.go:39` | `Progress(done,total,phase)` doesn't say *which* segment — the root of state, WebUI, and Prometheus alike |
| Connections per run | `newPool` | providers cap the count; Watch, WebUI, and metrics must not steal them from each other |

## 5. Pitfalls of the individual features

**Inbox directory.** When is a file done? An 80 GB movie over SMB can sit
incomplete for minutes (size stable over N seconds, react only to `rename`,
ignore `.part` — a decision, not something derivable). US3 v1 only allows
three-letter extensions: `.mpeg` gets rejected today via `cli.Die`; in the
service that has to become a rejected job. `os.Rename` to `done/` fails
across volume boundaries — the normal case on a Synology. And the token
belongs not only in the database but also next to the moved file.

**State.** The first write operation isn't progress, it's the **token,
before the first article goes out**. `token.New` draws 32 bytes from
`crypto/rand`; if the process is lost right after, the articles sit
unfindable on Usenet and occupy space until the retention period ends.

**Scripts.** The password is derivable from the token — a script with the
token in its environment holds the key. That's intentional, but it means
the script directory and its permissions are security-relevant, and the
token must not end up in logs that leave the premises. On top of that,
timeout and cancellation are needed, or a hanging script blocks the queue.

**Prometheus.** The token must **not** show up as a label — cardinality,
and it would appear in every scrape response. The metrics endpoint and the
WebUI don't belong unprotected on the network; the WebUI controls uploads.

## 6. Guardrail from the spec

Spec §6 ends with: "The system thus remains fully stateless: token in,
everything else is derivable or discoverable."

Measured against that: **after losing state, `health.Check` must be able to
reconstruct the same status.** State is a shortcut, never a prerequisite.
This keeps the spec untouched — these features are tooling, not format.

## 7. Order

1. `context`, retry/reconnect, typed NNTP errors, the deadlock in `submit`
2. An event per article instead of a counter
3. Job model and state store, token first
4. Then in parallel: Watch, scripts, Prometheus, WebUI

Orthogonal to this, with its own urgency: the memory question from point 1.

> **Status 2026-09-13:** all four points are done. The
> memory question went with points 1 through 3 — `upload.CheckMemory` refuses
> a job before it starts. Still open from section 1 is moving the PAR2
> recovery blocks to disk; until then the service turns down jobs that are
> too large upfront. Also still open from section 4: the connections are
> opened per run, not held by the service.

## 8. Decisions (2026-09-10)

- **PAR2 stays in memory.** Target sizes are 1080p (8–15 GB → 0.8–1.5 GB
  RAM) and occasionally 4K (25–60 GB → 2.5–6 GB). The daemon checks
  `recovery% × file size` against free memory before every job and **refuses
  before it starts**, instead of getting caught by the OOM killer mid-upload.
  Spilling to disk is plan B, in case things get tight (2 GB Raspi).
- **Exactly one upload job at a time.** Simplifies memory, connection count,
  and state considerably.
- **One process as the daemon.** The CLI talks to it over the HTTP API —
  otherwise nobody knows how many NNTP connections are currently open.
  Exception: `info` and `nzb` stay local, they compute only from the token
  and must work even with the daemon off.
- **WebUI via `embed`**, uses the same REST API as the CLI. (Superseded:
  the page is now server-rendered with its own optional password, and the
  REST API stays for the CLI and scripts —
  [pumpwerk-ui-design.md](pumpwerk-ui-design.md).)
- **API on the LAN with a bearer token.** The daemon holds the credentials
  and every token; the password is derivable from a token.
- **State:** a directory, no SQLite. One JSON file per job with the metadata,
  and a bitmap for segment progress (60 GB / 375 KiB = 156,000 segments =
  20 KB). With one job at a time, a database would be effort without
  benefit, and a broken JSON file gets fixed by hand.
- **Credentials from a `pmpwrk.conf`** in the style of NZBGet (`key = value`,
  commentable, no new dependency). Deliberately not the environment alone, as a
  secret manager would supply it: a system service starts after a reboot
  without a session, and a secret manager needs an unlocked keychain.
  Mitigation: one value may pull `${US3_ACCESS}` from the environment, so
  manual starts can keep the credentials out of the file. A warning at startup if the file is looser than
  0600; the password never appears in logs or API responses.
- **`done/`:** the daemon moves the file and touches nothing else after
  that. The post-process script can delete it.
- **Aftercare:** a periodic `check` across all known tokens, and automatic
  reposting on loss.

### Consequences that follow from this

**Auto-repost and "delete the source" pull against each other.** Reposting
only works from the unmodified source (Spec §6); recovery from PAR2 without
the source isn't built yet. The daemon therefore keeps the source path in
the job state and checks existence **and** size against the token before a
repost. If it's missing, this is only reported. The WebUI shows the repair
status per upload: *source present* / *PAR2 only* / *no longer repairable*.

**Automatic posting is irreversible** and needs guardrails: a cap on
reposts per token and time period, aborting instead of retry-looping on
persistent failure, `MAX_GEN` = 8 as a hard limit. A bug in loss detection
must not flood Usenet overnight.

**Connection limits apply to the account, not the process.** If `turbine`
streams on the same machine while `pmpwrk` uploads, that adds up — the
daemon only knows about its own connections.

## 9. Decisions (2026-09-13)

Taken once the plans were done, on what was left over. Each one names what
was weighed against it, so a later reversal starts from the argument rather
than from scratch.

- **Repair from PAR2 in-process, via `gf2p16`** — built, see
  `par2.Repair`, `par2.ReadInventory` and `internal/pumpwerk/rescue`. The
  matrix inversion is written here rather than delegated to par2cmdline. Delegating would mean
  putting the whole ZIP stream and the PAR2 set on disk first — 25–60 GB of
  free space for a 4K film, plus a statically built par2cmdline for DSM.
  In-process, nothing touches the disk. Two things turned out differently
  than assumed when this was decided:

  `gf2p16.Matrix` already has `Inverse()`, so the "hardest piece of
  arithmetic in the project" was the part that was already done — what had
  to be written is setting up the system of equations, not solving it.

  And the fetching is not selective at all. Reed-Solomon needs **every**
  block still present to compute the ones that are gone, so a rescue pulls
  practically the whole upload back out of Usenet: tens of gigabytes to
  recover a few megabytes. That is why it sits behind
  `Aftercare.AutoRescue`, off by default, rather than running on its own.

  Checked against par2cmdline, not against ourselves: a set par2cmdline
  generated gets repaired by us (`TestRepairReconstructsAPar2cmdlineSet`).

- **PAR2 blocks: memory when they fit, several passes when they don't.** A
  job no longer fails for being big — it just takes longer. This supersedes
  "PAR2 stays in memory" from section 8 and its plan B.

  The first shape of this decision was "spill to disk", and it was wrong.
  `par2.Encoder.flushBlock` multiplies **every** data block into **every**
  recovery block, so blocks on disk would be read and written back once per
  data block:

  | source, 10 % | data blocks | recovery | memory | naive disk I/O |
  |---|---|---|---|---|
  | 15 GB | 3,907 | 391 × 3.8 MB | 1.5 GB | 11.7 TB |
  | 40 GB | 4,007 | 401 × 10 MB | 4.0 GB | 32.1 TB |
  | 60 GB | 4,007 | 401 × 15 MB | 6.0 GB | 48.1 TB |

  Terabytes, not gigabytes. What works instead is cutting the recovery set:
  each pass holds only its own slice and reads the source again
  (`par2.NewEncoderRange`, `upload.Options.PAR2Budget`/`Reopen`). At 60 GB
  with a 2 GB budget that is three passes — 180 GB read, nothing written.

  Two things make it possible. The stream is reproducible byte for byte
  (Spec §6), so every pass sees the same data blocks. And the index packets
  are placed by a block's position in the whole set, so the passes'
  partial streams concatenate into exactly the stream a single pass would
  have produced — checked against par2cmdline, not just against ourselves
  (`TestPar2cmdlineAcceptsAGroupedSet`).

  What this costs: `Upload.MaxRecoveryMB` is now a budget rather than a
  limit that refuses, and the memory need itself is unavoidable at
  `Recovery% × ZipSize` — no block geometry changes it.

- **Connection pool: dropped, and measured first.** The analysis asked for a
  persistent pool for continuous operation. It was timed against a real provider
  before anything was built — `TestConnectionSetupCost` in
  `internal/shared/nntp`, which skips itself without `US3_TEST_ACCESS` and
  never posts:

  | | posting host | reading host |
  |---|---|---|
  | one connection, dial (TLS) | 223 ms | 145 ms |
  | …plus AUTHINFO | 60 ms | 63 ms |
  | …plus MODE READER | 32 ms | 26 ms |
  | 8 connections in parallel, mean of 3 | **271 ms** | **273 ms** |

  Because the pool opens them all at once, the eighth connection costs
  practically nothing beyond the first: a complete set stands in about a
  quarter of a second. Against an upload that runs for minutes to hours,
  that is noise, and the aftercare opens its connections once per round — by
  default once a week. A pool would buy a fraction of a percent and pay for
  it with keepalive handling, reconnects after idle timeouts, and a cap that
  must not exceed what the account allows. Not worth it.

  Conditions: measured from a line with 27 ms RTT to the host (2.8 ms
  jitter, no loss) while an unrelated download was running, so the numbers
  are an upper bound rather than a best case — which only makes the
  conclusion safer. On a slower line the absolute numbers move; the ratio
  against an hours-long upload does not. `go test -run
  TestConnectionSetupCost -v` with `US3_TEST_ACCESS`, `US3_TEST_POST_HOST`
  and `US3_TEST_READ_HOST` set takes them again.

  The reading side is a different case and has a pool
  (`internal/turbine/pool`, docs/webdav-design.md §1.4). There the reason
  is correctness rather than speed: a WebDAV client requests in parallel,
  and a library would otherwise need one connection per entry. The
  measurement above stays valid for what it measured.

- **WebDAV first, FUSE after.** `turbine` serves the file over WebDAV on the
  same range machinery `stream` already uses. That needs no kernel module,
  no macFUSE, and nothing a DSM update can break, and it is the only option
  that reaches Windows without rebuilding: Windows has no FUSE, its
  equivalent is WinFsp, and the Go binding for it needs cgo — which would
  cost the static cross-compiled Synology build. Whoever wants a drive
  letter mounts the WebDAV share with `rclone` (WinFsp on Windows, FUSE on
  Linux, macFUSE on macOS) or with `davfs2`. Windows can also map WebDAV
  natively through the WebClient service, but its redirector caps file size
  by registry (`FileSizeLimitInBytes`, about 50 MB by default) and is slow
  with large files — to be measured, not assumed. FUSE stays worthwhile only
  where it is cheap: Linux, pure Go via `hanwen/go-fuse`, for the NAS
  itself. SMB and NFS were dropped: writing an SMB server is a project of
  its own and Windows holds port 445, and Windows only speaks NFS in Pro and
  Enterprise.
