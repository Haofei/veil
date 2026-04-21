package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTailFileReturnsLastNonEmptyLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "veil.log")
	content := "first\n\nsecond\nthird\nfourth\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write log file: %v", err)
	}

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open log file: %v", err)
	}
	defer file.Close()

	lines, err := tailFile(file, 2)
	if err != nil {
		t.Fatalf("tailFile() error = %v", err)
	}

	want := []string{"third", "fourth"}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("tailFile() = %v, want %v", lines, want)
	}
}

func TestTailFileWithZeroLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "veil.log")
	if err := os.WriteFile(path, []byte("line\n"), 0644); err != nil {
		t.Fatalf("write log file: %v", err)
	}

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open log file: %v", err)
	}
	defer file.Close()

	lines, err := tailFile(file, 0)
	if err != nil {
		t.Fatalf("tailFile() error = %v", err)
	}
	if len(lines) != 0 {
		t.Fatalf("tailFile() = %v, want empty", lines)
	}
}
