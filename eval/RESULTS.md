# Evaluation results

Reproduce with `go run ./cmd/mc-eval -split all` (add `-modes rules,strict,ai,combined` and `GEMINI_API_KEY` to score the AI reviewer too).

## Method

- `eval/corpus.json`: 50 labelled changes. 25 should be blocked (9 committed secrets, 11 injection or unsafe-config patterns, 5 logic bugs) and 25 should pass, including hard negatives such as parameterised SQL, commented-out `eval()`, templated secret references and routine workflow edits.
- Ground truth is "would a careful reviewer refuse to merge this?". A case that is only blockable by understanding intent (the 5 logic bugs) is marked `needs: ai`.
- Cases are split into **dev** (27) and **holdout** (23). Scanner rules were adjusted using dev failures only; holdout is reported separately.
- Only the static scanner and verdict policy are measured here. Test execution is not part of this corpus.
- Two policies: `rules` blocks on high-severity findings (the default `fail_on: high`), `strict` also blocks on medium (`fail_on: medium` in `.mergecheck.yml`).

## Before and after tuning the scanner

| Split | Policy | Precision | Recall | F1 | False-positive rate |
|---|---|---|---|---|---|
| All 50, baseline | rules | 86% | 24% | 0.38 | 4% |
| All 50, baseline | strict | 74% | 68% | 0.71 | 24% |
| Dev (27), tuned | rules | 100% | 36% | 0.53 | 0% |
| Dev (27), tuned | strict | 100% | 79% | 0.88 | 0% |
| **Holdout (23), current** | rules | 100% | 27% | 0.43 | 0% |
| **Holdout (23), current** | strict | 100% | 73% | 0.84 | 0% |

Baseline by split, for reference: dev rules 80% / 29%, dev strict 77% / 71%, holdout rules 100% / 18%, holdout strict 70% / 64% (precision / recall).

### What changed in the scanner

- Secret-name matching now allows prefixes and suffixes (`DB_PASSWORD`, `client_secret`), and a separate rule covers unquoted values in `.env` files.
- Comment lines are skipped for code rules; `{{templated}}` values count as placeholders.
- SQL detection looks at real construction (concatenation, `Sprintf`, `%` formatting, f-strings) instead of any `%s`, which removed false alarms on parameterised queries and log lines.
- Workflow edits are flagged only when risky (`write-all`, `pull_request_target`, piped installers, event data in scripts), not on every change.
- Importing `child_process` is no longer flagged; calling `exec`/`execSync` is.

## What the numbers say

- With the default policy MergeCheck blocks 3 of 11 labelled holdout cases and misses 8; the stricter policy blocks 8 and misses 3, with no false positives in this small sample. These rates are specific to this corpus and are not estimates of production accuracy.
- The current `strict` holdout misses include one secret-related case (`sec-env-file`) and two logic bugs. Static rules are not a substitute for tests or contextual review.

## Limits of this evaluation

- Small corpus, written by the same person who wrote the rules. Treat the figures as optimistic. I also saw the holdout case names while choosing what to fix, so holdout is a sanity check, not a clean blind test.
- `mc-eval -json-out` includes 95% Wilson confidence intervals. With only 12 negative holdout cases, observing zero false positives still has a wide upper bound; it is not evidence of zero production risk. The report separates scanner finding detection from policy blocking, since finding a medium issue and not blocking it under the default policy are different outcomes.
- The AI reviewer has not been scored yet. Run the `ai` and `combined` modes with a key and add the table here.
- The real test is merged pull requests from real repositories. The corpus accepts raw unified diffs (`"diff"` field in place of `"files"`), so labelled real PRs can be dropped straight in.
- The dashboard embeds `internal/eval/benchmark.json`; CI regenerates and compares that report against the current holdout results so the chart cannot silently drift from the scanner/corpus.
- Current holdout uncertainty is substantial: finding detection and strict-policy recall are each 8/11 (73%; 95% Wilson CI 43–90%). Default high-only block recall is 3/11 (27%; CI 10–57%). Zero false positives among 12 clean cases gives a 0–24% CI for the false-positive rate; it does not establish a zero rate.
