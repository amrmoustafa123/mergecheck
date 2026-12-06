// mc-eval scores MergeCheck against a labelled corpus.
//
//	go run ./cmd/mc-eval -corpus eval/corpus.json -modes rules,strict -split all
//
// Modes: rules (scanner, fail on high), strict (scanner, fail on medium and up),
// ai (Gemini only), combined (scanner + Gemini). The AI modes need GEMINI_API_KEY.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"mergecheck/internal/ai"
	"mergecheck/internal/eval"
	"mergecheck/internal/store"
)

func main() {
	corpus := flag.String("corpus", "eval/corpus.json", "labelled cases (JSON)")
	modes := flag.String("modes", "rules,strict", "comma list: rules, strict, ai, combined")
	split := flag.String("split", "all", "all, dev or holdout")
	out := flag.String("out", "", "write the Markdown report here as well")
	jsonOut := flag.String("json-out", "", "write a reproducible JSON report here as well")
	model := flag.String("model", os.Getenv("GEMINI_MODEL"), "Gemini model for ai modes")
	flag.Parse()

	raw, err := os.ReadFile(*corpus)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var all []eval.Case
	if err := json.Unmarshal(raw, &all); err != nil {
		fmt.Fprintln(os.Stderr, "corpus:", err)
		os.Exit(1)
	}
	cases := eval.Filter(all, *split)
	corpusHash := fmt.Sprintf("%x", sha256.Sum256(raw))

	policies := map[string]eval.Policy{
		"rules":    {Name: "rules (fail on high)", FailOn: "high", Rules: true},
		"strict":   {Name: "strict (fail on medium)", FailOn: "medium", Rules: true},
		"ai":       {Name: "AI only", UseAI: true},
		"combined": {Name: "rules + AI", FailOn: "high", Rules: true, UseAI: true},
	}
	var rev eval.Reviewer
	if key := os.Getenv("GEMINI_API_KEY"); key != "" {
		if *model == "" {
			*model = "gemini-3.5-flash-lite"
		}
		client := ai.New(key, *model)
		rev = func(ctx context.Context, c eval.Case, annotated string, f []store.Finding) (*ai.Result, error) {
			time.Sleep(time.Second) // stay under rate limits
			res, err := client.Review(ctx, ai.Input{Repo: "eval/" + c.ID, Title: c.Desc, Author: "eval", AnnotatedDiff: annotated, Findings: f, TestsStatus: "skipped"})
			if err != nil {
				return nil, err
			}
			return &res, nil
		}
	}

	var order []string
	results := map[string]eval.Summary{}
	for _, m := range strings.Split(*modes, ",") {
		p, ok := policies[strings.TrimSpace(m)]
		if !ok {
			fmt.Fprintln(os.Stderr, "unknown mode:", m)
			os.Exit(1)
		}
		if p.UseAI && rev == nil {
			fmt.Fprintf(os.Stderr, "skipping %q: set GEMINI_API_KEY\n", m)
			continue
		}
		outs := eval.Run(context.Background(), cases, p, rev)
		for _, o := range outs {
			if o.Err != nil {
				fmt.Fprintf(os.Stderr, "%s: %s: %v\n", m, o.Case.ID, o.Err)
			}
		}
		order = append(order, p.Name)
		results[p.Name] = eval.Summarize(outs)
	}
	md := eval.Markdown(fmt.Sprintf("Split: %s", *split), cases, order, results)
	fmt.Print(md)
	if *out != "" {
		if err := os.WriteFile(*out, []byte(md), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if *jsonOut != "" {
		report := eval.BenchmarkReport{SchemaVersion: 1, Split: *split, SampleCount: len(cases), CorpusSHA256: corpusHash}
		detected := eval.Run(context.Background(), cases, policies["rules"], nil)
		for _, outcome := range detected {
			hasFinding := len(outcome.Findings) > 0
			switch {
			case outcome.Case.ShouldBlock && hasFinding:
				report.Detection.TP++
			case outcome.Case.ShouldBlock && !hasFinding:
				report.Detection.FN++
			case !outcome.Case.ShouldBlock && hasFinding:
				report.Detection.FP++
			default:
				report.Detection.TN++
			}
		}
		report.Detection.Recall = ratio(report.Detection.TP, report.Detection.TP+report.Detection.FN)
		report.Detection.RecallCI = eval.IntervalFor(report.Detection.TP, report.Detection.TP+report.Detection.FN)
		report.Detection.FPR = ratio(report.Detection.FP, report.Detection.FP+report.Detection.TN)
		report.Detection.FPRCI = eval.IntervalFor(report.Detection.FP, report.Detection.FP+report.Detection.TN)
		for _, name := range order {
			summary := results[name]
			policy := eval.PolicyScore{Name: name, TP: summary.TP, FP: summary.FP, FN: summary.FN, TN: summary.TN,
				Precision: summary.Precision, PrecisionCI: eval.IntervalFor(summary.TP, summary.TP+summary.FP),
				Recall: summary.Recall, RecallCI: eval.IntervalFor(summary.TP, summary.TP+summary.FN),
				F1: summary.F1, FPR: summary.FPR, FPRCI: eval.IntervalFor(summary.FP, summary.FP+summary.TN)}
			for category, stats := range summary.ByCategory {
				policy.CategoryRecall = append(policy.CategoryRecall, eval.CategoryScore{Name: category, Caught: stats.Caught, Total: stats.Total,
					Recall: float64(stats.Caught) / float64(stats.Total), RecallCI: eval.IntervalFor(stats.Caught, stats.Total)})
			}
			sort.Slice(policy.CategoryRecall, func(i, j int) bool { return policy.CategoryRecall[i].Name < policy.CategoryRecall[j].Name })
			report.Policies = append(report.Policies, policy)
		}
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(*jsonOut, append(data, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}
