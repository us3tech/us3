# Spike: STAT answers from an index that outlives the body

Question: can a health check trust `STAT 223` as proof that an article is
still readable? (Spec §7.7)

## Method

Read-only, nothing was posted. Against one provider (the provider used for
testing), group `alt.binaries.test`:

1. `GROUP` for the article-number range `low`..`high`.
2. Article numbers drawn as `low + u²·(high − low)` with `u` uniform in
   [0, 1), which weights the sample towards old articles.
3. `XOVER` for the date and message-ID of each drawn number.
4. `STAT` on two connections and `BODY` on one.

First run: 300 articles, 0 to 18 years old. Second run: 20 further articles
that again answered `STAT 223` but `BODY 430`.

## Result by article age

| Age (years) | Sampled | `STAT` 223 | Body really there | `STAT` 223 but `BODY` 430 |
|---|---|---|---|---|
| < 1 | 38 | 37 | 37 | 0 |
| 1 | 38 | 27 | 15 | 12 |
| 2 | 43 | 6 | 5 | 1 |
| 3 | 29 | 8 | 8 | 0 |
| 4 | 18 | 3 | 2 | 1 |
| 5 | 4 | 3 | 3 | 0 |
| 6 to 18 | 130 | 106 | 106 | 0 |

Per year within 6 to 18 (sampled / `STAT` 223 / body there; the last column
is 0 in every row): 6: 13/12/12, 7: 3/3/3, 8: 7/7/7, 9: 10/9/9, 10: 13/13/13,
11: 30/19/19, 12: 13/10/10, 13: 8/6/6, 14: 8/3/3, 15: 3/3/3, 16: 6/5/5,
17: 11/11/11, 18: 5/5/5.

Among articles about one year old, 12 of the 27 that `STAT` called present
had no body.

## Recheck of the second run

The 20 articles were rechecked in three rounds 20 seconds apart, each round on
a fresh connection:

- `STAT`: always 223.
- `ARTICLE` and `BODY`: always 430.
- `HEAD`: 430 for 19 of the 20, 221 for one.

The state is persistent, not a transient replication lag. Two simultaneous
connections never disagreed on `STAT`.

## Conclusion

- `STAT` is not evidence that an article is readable; for articles around one
  year old it overstated presence by almost half.
- `HEAD` is a better, but not a sufficient, probe (one miss in 20).
- A health check therefore uses `HEAD` plus a rotating sample fetched in full
  with `ARTICLE`, and widens to every article of the upload when a sample
  body is missing (Spec §7.7).
- Spec §5 (`STAT` right after the upload) is unaffected: a freshly posted
  article has its body.
