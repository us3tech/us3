# Spike: offset map into a classic RAR upload

Question: can a classic upload (NZB → RAR volumes + PAR2) be read at any
file offset straight from its articles, without downloading the archive?
(Spec §12)

## Method

Read-only, nothing was posted. One real NZB of a recent upload: 56 RAR5
volumes of about 101 MB, 31 PAR2 files, 9,696 articles, obfuscated file
names, password in `{{…}}` in the NZB file name. A throwaway program:

1. fetched the first article of every volume and parsed the RAR5 headers;
2. derived the offset map from the file headers;
3. checked it against two references it did not compute itself.

## Findings

- RAR5, **headers and data encrypted** (AES-256-CBC, PBKDF2-HMAC-SHA256),
  one stored, non-solid file of 5.35 GB. The header CRC confirmed the
  password.
- Every volume: data from byte 270, 96,176,698 bytes, followed by about
  4.9 MB (5 %) of RAR recovery record.
- The data areas sum to the unpacked size rounded up to 16 bytes.
- All volumes carry the same IV, and their data lengths are not multiples
  of 16: the CBC stream runs **across** volumes and is cut at arbitrary
  bytes. Decrypting per volume failed; decrypting the concatenated stream
  works.

## Checks

| Check | Reference | Result |
|---|---|---|
| Volume sizes | PAR2 file descriptions | 56/56 |
| Article → volume bytes | PAR2 slice MD5 + CRC32, 5 random slices incl. the last | 5/5 |
| File offset 0 | Matroska EBML header | present |
| SeekHead → Cues | Cues element at the mapped offset near the end | present |
| Cue positions | Cluster ID at the mapped offset, 16 positions over 14 volumes | 16/16 |
| Volume boundaries | Walking Matroska elements across 3 boundaries | landed exactly on the next cluster each time |
| Availability | `HEAD`, 200 random articles | 200/200 |

All of it took 93 articles (59 MB decoded) and 19 seconds.

## Not shown

- A byte-for-byte comparison against the file as a classic downloader
  extracts it.
- Compressed RAR, RAR4 and 7z: only one release was examined.
