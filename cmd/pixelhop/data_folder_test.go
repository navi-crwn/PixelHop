package main

import (
	"os"
	"strings"
	"testing"
)

func TestDataFolderOfSomebodyElse(t *testing.T) {
	dir := t.TempDir()
	if err := canWrite(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("the check left %v", left)
	}
	if err := canWrite(dir + "/missing"); err == nil || !strings.Contains(err.Error(), "cannot write to its data folder "+dir) {
		t.Errorf("err: %v", err)
	}
}
