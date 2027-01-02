package main

import (
	"errors"
	"net"
	"path/filepath"
	"testing"
)

func TestRunRejectsBusyDashboardBeforeLoadingFiles(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	// A missing input would give a different error if the scan got this far.
	missing := filepath.Join(t.TempDir(), "missing.csv")
	err = run([]string{missing}, listener.Addr().String())
	var opErr *net.OpError
	if !errors.As(err, &opErr) || opErr.Op != "listen" {
		t.Fatalf("run returned %v, want the dashboard listen error", err)
	}
}
