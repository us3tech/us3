# Metrics

`GET /metrics` returns the Prometheus text format. The endpoint sits behind
the same bearer check as the rest of the API — it reveals the operating
state. In the Prometheus configuration:

```yaml
scrape_configs:
  - job_name: pmpwrk
    static_configs:
      - targets: ['nas:8666']
    authorization:
      credentials: <Api.Token from pmpwrk.conf>
```

| Metric | Type | Meaning |
|---|---|---|
| `us3_jobs{status}` | gauge | jobs by status |
| `us3_upload_running` | gauge | 1 while an upload is running |
| `us3_paused` | gauge | 1 while the service is paused |
| `us3_queue` | gauge | pending jobs |
| `us3_upload_articles_done` | gauge | articles in the running upload |
| `us3_upload_articles_total` | gauge | articles it has to send in total |
| `us3_articles_posted_total` | counter | articles of completed uploads |
| `us3_bytes_uploaded_total` | counter | source bytes of completed uploads |
| `us3_bytes_posted_total` | counter | article bytes sent by uploads and reposts since the service started; starts at zero after a restart, lags by up to 5 s |
| `us3_repairable{state}` | gauge | `source`, `par2`, `none`, `unchecked` |
| `us3_articles_missing{kind}` | gauge | what was missing at the last check |
| `us3_uploads{colour}` | gauge | completed uploads by aftercare colour: `green`, `yellow`, `red`, `grey`; all four always present, 0 when none |
| `us3_reposts_total` | counter | automatic reposts |
| `us3_last_check_age_seconds` | gauge | age of the oldest check |

No `_total` suffix on the gauges: Prometheus reserves it for counters, and
`promtool check metrics` rejects the mix. `internal/pumpwerk/api` has a test
that runs the output through `promtool` when it is installed, and skips
cleanly when it is not.

The aftercare fills the last four. It checks every completed upload every
`Aftercare.IntervalHours` (168 by default, 0 turns the checks off, a negative
value does not load) and records what is missing. `us3_repairable` says what
each upload still hangs on: `source` while the unchanged source file is
reachable — then any loss is healable, byte for byte (Spec §6) — `par2` once
only the recovery blocks carry, `none` when neither does, and `unchecked`
before the first check. Whether PAR2 still
carries is counted in blocks, not in articles: a lost segment is not one lost
block, and a PAR2 article is not one recovery block.

**No token, no filenames.** A label sits in every scrape response and in
every time series. The token is the key to the file (Spec §2), and the
filename reveals what was uploaded.

## Three alerts worth having

```yaml
- alert: US3NoLongerRepairable
  expr: us3_repairable{state="none"} > 0
  annotations:
    summary: An upload can be saved neither from the source nor from PAR2.

- alert: US3AftercareAsleep
  expr: us3_last_check_age_seconds > 1209600   # 14 days
  annotations:
    summary: No upload has been checked in two weeks.

- alert: US3PausedForADay
  expr: us3_paused == 1
  for: 24h
  annotations:
    summary: pmpwrk has been paused for a day.
```
