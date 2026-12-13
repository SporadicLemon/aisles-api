package main

import (
	"strings"
	"testing"
)

func TestRunRefusesBadConfig(t *testing.T) {
	t.Parallel()
	err := run(t.Context(), func(string) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunFailsWhenDatabaseUnreachable(t *testing.T) {
	t.Parallel()
	env := map[string]string{"DATABASE_URL": "postgres://x:y@127.0.0.1:1/none?sslmode=disable&connect_timeout=1"}
	if err := run(t.Context(), func(k string) string { return env[k] }); err == nil {
		t.Fatal("started without a database")
	}
}
