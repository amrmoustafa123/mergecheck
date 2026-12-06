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
			*model = "gemini-2.5-flash"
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
		for _, name := range order {
			summary := results[name]
			report.Policies = append(report.Policies, eval.PolicyScore{Name: name, TP: summary.TP, FP: summary.FP, FN: summary.FN, TN: summary.TN,
				Precision: summary.Precision, Recall: summary.Recall, F1: summary.F1, FPR: summary.FPR})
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
