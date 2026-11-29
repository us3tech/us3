# Processing scripts

`pmpwrk` runs a script before and after every upload, when `Script.Pre` or
`Script.Post` is set, and one when an upload turns red, when `Script.Notice`
is set. The metadata sits in the environment, after the model of NZBGet.

| Variable | Meaning |
|---|---|
| `US3_EVENT` | `pre`, `post` or `red` |
| `US3_JOB_ID` | the job's ID |
| `US3_SOURCE` | absolute path of the source file |
| `US3_SIZE` | size in bytes |
| `US3_TOKEN` | the token — still empty at `pre` |
| `US3_GROUP` | newsgroup |
| `US3_STATUS` | `running` at `pre`; `done`, `failed` or `rejected` at `post` |
| `US3_ERROR` | error text, otherwise empty |
| `US3_SEGMENTS` | number of segments |
| `US3_PAR2_PARTS` | number of PAR2 articles |
| `US3_DURATION` | duration in seconds |
| `US3_REASON` | at `red`: why the upload needs a person, one sentence; otherwise empty |

**The pre-script has a veto:** if it ends with a code ≠ 0, nothing gets
uploaded and the job counts as failed.

**The post-script can no longer prevent anything.** It also runs after a
failure, and its own error is only logged — the articles are already in
Usenet by then.

Every script is terminated after `Script.Timeout` seconds (default 300), so
a hanging script doesn't block the queue. Whatever a script prints, on
standard output or standard error, goes line by line into pmpwrk's log
(`script`, with the event and the job), the token replaced by `us3…` — as
written and in its URL-escaped and base64 forms (padded or not, standard or
URL alphabet); any other encoding passes. This is best effort: the filter
works line by line, so base64 wrapped across lines (GNU `base64` wraps at 76
columns) passes too. On
macOS and Linux the script runs in its own process group and the whole group
is killed — otherwise a background job it started (`ffmpeg`, a copy) would
keep running and hold the file open. Windows does the same with a job object,
see below.

## The notice script

`Script.Notice` runs once when an upload **turns red** — something is
missing and nothing will repair it on its own
([pumpwerk-aftercare-design.md](pumpwerk-aftercare-design.md) §1, §4). It is not run again while the
upload stays red, not for an acknowledged upload, not when a setting change
makes uploads red (each one's notice follows at its next check), and not
after a restart. pmpwrk marks an upload as notified only after the script
ran; if pmpwrk is killed in between, the script may run a second time for
the same upload at its next check — it is never skipped. It gets the post-script's environment with
`US3_EVENT=red`, `US3_STATUS=done` and the reason in `US3_REASON`, in the
language of `Web.Language` (otherwise the service's). pmpwrk knows no mail,
messenger or webhook; the script is the bridge to whichever one you use. Its
exit code changes nothing, an error only goes into the log.

A webhook, in one line:

```sh
#!/bin/sh
curl -fsS -m 20 --data-urlencode "text=pmpwrk: $US3_REASON ($US3_SOURCE)" https://hooks.example.invalid/pmpwrk
```

Or a mail:

```sh
#!/bin/sh
printf '%s\n' "$US3_REASON" | mail -s "pmpwrk: $(basename "$US3_SOURCE") needs you" me@example.invalid
```

## On Windows

The extension decides how a script runs:

| Extension | Runs as |
|---|---|
| `.ps1` | `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File <path>` |
| `.bat`, `.cmd`, `.exe` | directly — a batch file through `cmd.exe`, as Windows does it |

Paths with spaces are fine (`C:\Users\Max Muster\hooks\pre.ps1`). The
script gets no console window (`CREATE_NO_WINDOW`), since pmpwrk has none
either; its output still goes to the log, a trailing CR removed.

The script runs in a **job object**, and so does everything it starts — it
is put there before it runs its first instruction. A timeout terminates the
job, which ends the script and all its children at once: a `ping` or a copy
left behind cannot hold the output open or keep the queue waiting. Unlike on
macOS and Linux, a process the script leaves running in the background ends
as well when the script does; whatever must outlive it has to be started
another way (a scheduled task, a service).

The notice script as PowerShell, `notice.ps1`:

```powershell
$body = @{ text = "pmpwrk: $env:US3_REASON ($env:US3_SOURCE)" }
Invoke-RestMethod -Method Post -TimeoutSec 20 -Body $body -Uri https://hooks.example.invalid/pmpwrk
```

Or as a batch file, `notice.bat`, with the `curl.exe` that Windows ships:

```bat
@echo off
curl -fsS -m 20 --data-urlencode "text=pmpwrk: %US3_REASON% (%US3_SOURCE%)" https://hooks.example.invalid/pmpwrk
```

## What the script does not get

The script inherits the service's environment, minus the credentials:
`US3_ACCESS`, `NNTP_USER`, `NNTP_PASS`, `US3_API_TOKEN`, and every variable
that `Server.Access`, `Server.Pass`, `Second.Access`, `Second.Pass`,
`Web.Password` or `Api.Token` reads through `${…}` — `SECOND_ACCESS` for
the second provider, say. Any variable whose name ends in `_ACCESS`, `_PASS`,
`_PASSWORD` or `_TOKEN` stays out too, whatever it is called. On Windows,
where variable names ignore case, the filter does too: `us3_access` stays out
as well. The token is enough to read the file; the server
password would additionally allow posting under this account, and the page's
password and the API token would open pmpwrk itself; no script needs them.

## The token is the key

`US3_TOKEN` is enough to read the file — the password can be derived from it
(Spec §2). A script that gets it has full access. It follows that:

- The script directory and its permissions are security-relevant.
- Don't write the token to logs that leave the machine.
