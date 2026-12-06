# AI reviewer: improvements and evaluation

## In plain English

MergeCheck asks an AI model to inspect the changed code in a pull request and report bugs it can support with evidence. We want the reviewer to catch genuine problems without blocking harmless changes.

The first external test used 174 real pull requests known to contain bugs. The reviewer was not told what the bug was. A different AI model compared each review with the known bug afterward. The reviewer identified 2 known bugs in the 134 cases that could be scored. This is a poor baseline, not a result to celebrate: it shows that this reviewer setup missed most of the known defects in this test.

We have since changed the reviewer instructions and selected a more capable default model to try to catch more bugs. We have **not yet measured whether those changes improved the score**. The baseline cases have already been examined, so reusing them to tune the reviewer and then claiming success would not be a fair test.

## What changed in the reviewer

The production default model changed from `gemini-3.5-flash-lite` to `gemini-3.5-flash`. The review instructions now ask it to:

- inspect every changed file and trace important data and control flow through the affected code;
- compare changed behavior with surrounding code and tests;
- check realistic edge cases, failures, state changes, and interactions between files;
- look for correctness, security, data loss, broken invariants, concurrency, and error-handling defects;
- treat scanner results as leads to verify, not proof;
- report only concrete, actionable defects, with a triggering scenario, consequence, and suggested fix; and
- block only when there is an evidence-backed defect, rather than a speculative risk.

The response temperature was lowered from `0.2` to `0.1` to make reviews somewhat more consistent. Instructions embedded in the diff and test output remain untrusted.

These are reasonable ways to improve the review process, not proof that the model catches more bugs. The larger model may cost more and take longer. A false-positive/clean-change test is also needed to ensure stronger bug detection does not just mean more unjustified blocks.

## External benchmark and baseline

The evaluator uses [CR-Bench Verified](https://huggingface.co/datasets/rghosh8/cr-bench-verified), pinned to revision `be762b011956592b5f683c354c2b962c154d7028`. It contains 174 known-defect cases. This dataset is independent of the author-created scanner corpus, but it contains positive defect examples only.

For each selected case, the evaluator fetches the original pull request diff. The reviewer receives the diff and neutral metadata; it does not receive the dataset's bug description, correct fix, category, or severity. After the review is complete, a separate Gemini model judges whether the review identified the known bug. A generic `BLOCK` is not counted as detection: the review must describe the same root cause or a materially equivalent manifestation. The judge returns a rationale, but the committed report stores aggregate metrics only.

Before sending a diff to the models, the tool:

- skips diffs above the 60 KB review-size limit;
- skips unavailable diffs; and
- skips a diff if the built-in scanner finds likely credentials on added lines.

The tool writes aggregate progress after each case. The committed baseline is in [`../eval/crbench-verified.json`](../eval/crbench-verified.json); its methodology and results are also summarized in [`../eval/RESULTS.md`](../eval/RESULTS.md).

| Baseline measure | Result |
|---|---:|
| Cases in the pinned dataset | 174 |
| Cases with a successful reviewer and judge result | 134 (77% coverage) |
| Model-judged detections | 2 / 134 (1.5%) |
| 95% Wilson interval for the detection rate | 0.4%–5.3% |
| AI `BLOCK` verdicts among successful reviewer calls | 31 / 135 (23.0%) |
| Diff skips | 39: 38 too large, 1 unavailable |
| Judge timeouts | 1 |
| Sensitive diffs skipped | 0 |

This baseline used `gemini-3.5-flash-lite` as reviewer and `gemini-3.1-flash-lite` as judge. It predates the prompt and reviewer-model improvements above. The confidence interval describes sampling uncertainty in this scored set; it does not account for judge mistakes, skipped cases, or differences from real-world pull requests.

## What the score does and does not mean

The 1.5% result is the separate model judge's estimate of how many known bugs the reviewer identified in the scorable cases. It is not a human-verified score, and the judge could be wrong. The result is a warning that this baseline reviewer missed many defects in this dataset; it is not a prediction that MergeCheck will catch only 1.5% of bugs in ordinary use.

CR-Bench Verified contains known-defect cases, not a matched set of harmless changes. It can measure known-defect detection (a form of recall) but cannot measure:

- precision: how many reported findings are genuine;
- false-positive rate: how often clean changes are incorrectly flagged; or
- production accuracy: performance across the varied pull requests MergeCheck sees in practice.

Coverage is incomplete. In particular, large diffs were skipped, so the measured cases may not represent the skipped ones. The detector also depends on an automated judge. These limitations must accompany any use of the score.

## How to run the benchmark

Set `GEMINI_API_KEY` and `GITHUB_TOKEN`, then run:

```sh
go run ./cmd/mc-crbench -limit 174 -out eval/crbench-verified.json
```

By default, the benchmark reviewer uses `gemini-3.5-flash` and the separate judge uses `gemini-3.1-flash-lite`. Override them with `-model` / `-judge-model` or `GEMINI_MODEL` / `GEMINI_JUDGE_MODEL`. `-seed` controls the deterministic category-balanced selection. The run can take a while and consume model quota; partial aggregate results are saved as it proceeds.

The command above runs the current harness on the pinned dataset; it does **not** reproduce the historical baseline score, because both the default reviewer and prompt have since changed. The previous implementation is available in Git history at commit `e560dfb`; model responses can still vary between runs. Do not silently overwrite the committed baseline with a new run.

## How to check whether the improvement worked

Do not tune against the already-inspected CR-Bench examples and describe the resulting score as an unbiased test. For a credible next measurement:

1. Freeze the reviewer model and prompt version before evaluation.
2. Use a fresh, independently selected blind set that was not used to write the prompt.
3. Keep the same diff limits, secret handling, reviewer/judge versions, and scoring definition across compared runs; report exclusions and coverage.
4. Have people with code-review experience independently judge at least a sample of both detected and missed cases, and disagreements with the AI judge.
5. Add an independently labeled set of harmless pull requests to measure false positives and precision.
6. Publish both results, uncertainty, sample sizes, model versions, costs, and latency. Do not claim production accuracy from a positive-only benchmark.

Run the Go test suite after changes to the reviewer:

```sh
go test ./...
```
