package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritePortFile(t *testing.T) {
	if err := writePortFile("", 3000); err != nil {
		t.Fatalf("empty path should be a no-op, got %v", err)
	}
	path := filepath.Join(t.TempDir(), "port")
	if err := writePortFile(path, 8080); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "8080" {
		t.Fatalf("port file = %q, %v; want 8080", got, err)
	}
}
