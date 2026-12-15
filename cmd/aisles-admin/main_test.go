package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/SporadicLemon/aisles-api/internal/importer"
	"github.com/SporadicLemon/aisles-api/internal/platform/dbtest"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestUnknownCommandPrintsUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"frobnicate"}} {
		var out bytes.Buffer
		err := run(t.Context(), args, env(map[string]string{"DATABASE_URL": "postgres://x"}), &out)
		if err == nil || !strings.Contains(out.String(), "import-stores") {
			t.Errorf("args %v: err %v, output %q", args, err, out.String())
		}
	}
}

func TestMissingConfigFails(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := run(t.Context(), []string{"migrate"}, env(nil), &out); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestMigrateRuns(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	var out bytes.Buffer
	if err := run(t.Context(), []string{"migrate"}, env(map[string]string{"DATABASE_URL": pool.Config().ConnString()}), &out); err != nil {
		t.Fatal(err)
	}
}

func TestLearnLayoutsRunsAndLogsItsResult(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	var out bytes.Buffer
	if err := run(t.Context(), []string{"learn-layouts"}, env(map[string]string{"DATABASE_URL": pool.Config().ConnString()}), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "layouts learned") || !strings.Contains(out.String(), `\"published\"`) {
		t.Fatalf("log: %s", out.String())
	}
}

func TestSkippedDeactivationIsAnError(t *testing.T) {
	t.Parallel()
	if err := importResultError(importer.Result{Kept: 10, Skipped: true}); err == nil {
		t.Fatal("a skipped deactivation must fail the job so it is noticed and retried")
	}
	if err := importResultError(importer.Result{Kept: 10}); err != nil {
		t.Fatal(err)
	}
}
