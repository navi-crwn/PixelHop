package app

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// The installer says "nothing below is executed" on a dry run, so it must leave no folder or file behind.
func TestInstallDryRunCreatesNothing(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	for _, run := range []string{"systemd", "docker"} {
		t.Run(run, func(t *testing.T) {
			dir, home, bin := t.TempDir(), t.TempDir(), t.TempDir()
			// The script only looks for Docker here. A stand-in lets this run on a computer without it.
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"install.sh", "go.mod"} {
				b, err := os.ReadFile(filepath.Join("..", "..", name))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("bash", "install.sh", "-y", "--no-star", "--dry-run", "--run", run, "--data", filepath.Join(dir, "data"), "--port", "8695")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("install.sh: %v\n%s", err, out)
			}
			var got []string
			filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if path != dir {
					got = append(got, d.Name())
				}
				return err
			})
			if !slices.Equal(got, []string{"go.mod", "install.sh"}) {
				t.Errorf("a dry run left things behind: %v", got)
			}
		})
	}
}

// Running the installer again keeps the port, the files and the hub of the install that is there.
func TestInstallAgainKeepsTheSettings(t *testing.T) { shellTest(t, "test_install_again.sh") }

// uninstall.sh --purge leaves every file that PixelHop did not make.
func TestPurgeLeavesTheFilesOfOthers(t *testing.T) { shellTest(t, "test_uninstall.sh") }

func shellTest(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	if out, err := exec.Command("bash", filepath.Join("..", "..", "tests", name)).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
