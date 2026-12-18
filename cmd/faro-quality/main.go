package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"faro/internal/pkg/quality"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("faro-quality", flag.ContinueOnError)
	flags.SetOutput(stderr)
	seed := flags.Int64("seed", quality.DefaultSeed, "seed for the synthetic dataset")
	rounds := flags.Int("rounds", quality.DefaultRounds, "number of pairs generated per scenario")
	workers := flags.Int("workers", quality.DefaultWorkers, "maximum number of orchestrator workers")
	format := flags.String("format", "text", "output format (text or json)")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || (*format != "text" && *format != "json") || *workers < 1 {
		fmt.Fprintln(stderr, "expected text or json format, a positive worker count, and no positional arguments")
		return 2
	}
	suite, err := quality.Generate(*seed, *rounds)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	report, err := suite.Evaluate(*workers)
	if err == nil {
		if *format == "json" {
			encoder := json.NewEncoder(stdout)
			encoder.SetIndent("", "  ")
			err = encoder.Encode(report)
		} else {
			err = writeText(stdout, report)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func writeText(out io.Writer, report quality.Report) error {
	var table strings.Builder
	w := tabwriter.NewWriter(&table, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "Synthetic dataset (seed %d, %d rounds, %d records, %d candidate pairs, %d workers)\n\n",
		report.Seed, report.Rounds, report.Records, report.Pairs, report.Workers)
	fmt.Fprintln(w, "Algorithm\tPrecision\tRecall\tF1\tPairs/sec\tTP\tFP\tFN\tTN")
	for _, m := range report.Measurements {
		fmt.Fprintf(w, "%s\t%.3f\t%.3f\t%.3f\t%.0f\t%d\t%d\t%d\t%d\n", m.Algorithm,
			m.Precision, m.Recall, m.F1, m.PairsPerSecond, m.TruePositive, m.FalsePositive, m.FalseNegative, m.TrueNegative)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Algorithm\tScenario\tTP\tFP\tFN\tTN")
	for _, m := range report.Measurements {
		for _, row := range m.Breakdown {
			fmt.Fprintf(w, "%s\t%s\t%d\t%d\t%d\t%d\n", m.Algorithm, row.Scenario,
				row.TruePositive, row.FalsePositive, row.FalseNegative, row.TrueNegative)
		}
	}
	w.Flush()
	_, err := io.WriteString(out, table.String())
	return err
}
