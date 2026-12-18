package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"faro/internal/pkg/quality"
)

func TestRunReport(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"-seed", "12", "-rounds", "2", "-workers", "1", "-format", "json"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	var report quality.Report
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Seed != 12 || report.Rounds != 2 || report.Workers != 1 || len(report.Measurements) != 2 {
		t.Fatalf("unexpected JSON report: %+v", report)
	}
	stdout.Reset()
	if code := run(args[:len(args)-2], &stdout, &stderr); code != 0 ||
		!strings.Contains(stdout.String(), "Pairs/sec") || !strings.Contains(stdout.String(), "other-pairs") {
		t.Fatalf("exit %d, incomplete text report: %s %s", code, &stdout, &stderr)
	}
}

func TestRunInvalidArguments(t *testing.T) {
	for _, args := range [][]string{{"-format", "csv"}, {"-rounds", "0"}, {"-workers", "0"}, {"extra"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, &stdout, &stderr)
		}
	}
}
