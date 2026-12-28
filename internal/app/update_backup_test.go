package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// updateBed is a small PixelHop checkout with a newer version at its origin, and a PATH whose sqlite3, cp and
// go are stand-ins. It returns a function that runs update.sh there.
func updateBed(t *testing.T, tools map[string]string) (dir string, run func(args ...string) (string, error)) {
	t.Helper()
	for _, x := range []string{"bash", "git", "cmp"} {
		if _, err := exec.LookPath(x); err != nil {
			t.Skip(x + " is not installed")
		}
	}
	root := t.TempDir()
	origin, dir, bin := filepath.Join(root, "origin"), filepath.Join(root, "app"), filepath.Join(root, "bin")
	script, err := os.ReadFile("../../update.sh")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		os.MkdirAll(filepath.Dir(name), 0o755)
		if err := os.WriteFile(name, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	// Only what the script needs, so a real sqlite3 on this computer does not join in.
	os.MkdirAll(bin, 0o755)
	for _, x := range []string{"bash", "git", "cmp", "cp", "rm", "mkdir", "chmod", "date", "sed", "head", "dirname", "grep", "sleep", "env", "cat"} {
		if p, err := exec.LookPath(x); err == nil {
			os.Symlink(p, filepath.Join(bin, x))
		}
	}
	write(filepath.Join(bin, "go"), "#!/bin/sh\necho built >> "+root+"/built\n", 0o755)
	for name, text := range tools {
		os.Remove(filepath.Join(bin, name))
		write(filepath.Join(bin, name), "#!/bin/bash\n"+text+"\n", 0o755)
	}
	write(filepath.Join(origin, "update.sh"), string(script), 0o755)
	write(filepath.Join(origin, "go.mod"), "module x\n", 0o644)
	write(filepath.Join(origin, ".gitignore"), "/data/\n/.env\n/backups/\n/bin/\n", 0o644)
	env := append(os.Environ(), "PATH="+bin, "HOME="+root, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	git := func(in string, args ...string) string {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir, c.Env = in, env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(origin, "init", "-q", "-b", "main")
	git(origin, "add", ".")
	git(origin, "commit", "-qm", "one")
	git(root, "clone", "-q", origin, dir)
	write(filepath.Join(origin, "new.txt"), "new\n", 0o644)
	git(origin, "add", ".")
	git(origin, "commit", "-qm", "two")
	write(filepath.Join(dir, ".env"), "PIXELHOP_DATA=./data\nHELINK_URL=https://hel.example.com\n", 0o600)
	write(filepath.Join(dir, "data", "pixelhop.db"), "the database", 0o600)
	write(filepath.Join(dir, "data", "pixelhop.db-wal"), "saved last", 0o600)
	return dir, func(args ...string) (string, error) {
		c := exec.Command("bash", append([]string{"update.sh"}, args...)...)
		c.Dir, c.Env = dir, env
		out, err := c.CombinedOutput()
		return string(out), err
	}
}

func updated(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "new.txt"))
	return err == nil
}

// The update promises a copy of the database first. When that copy cannot be made it used to go on, and the
// new version then changed the only database there was.
func TestUpdateStopsWhenTheDatabaseCannotBeCopied(t *testing.T) {
	good := `case "$2" in .backup*) f="${2#.backup \'}"; echo copy > "${f%\'}" ;; *) echo ok ;; esac`
	for name, tools := range map[string]map[string]string{
		"sqlite3 fails":       {"sqlite3": `echo "Error: database or disk is full" >&2; exit 1`},
		"the copy is empty":   {"sqlite3": `case "$2" in .backup*) f="${2#.backup \'}"; : > "${f%\'}" ;; *) echo ok ;; esac`},
		"the copy is damaged": {"sqlite3": `case "$2" in .backup*) f="${2#.backup \'}"; echo x > "${f%\'}" ;; *) echo "row 1 missing" ;; esac`},
		"cp fails":            {"cp": `echo "cp: No space left on device" >&2; exit 1`},
		"cp fails on the wal": {"cp": `case "$1" in *-wal) echo "cp: No space left on device" >&2; exit 1 ;; esac; /bin/cat "$1" > "$2"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir, run := updateBed(t, tools)
			out, err := run("--yes")
			if err == nil || !strings.Contains(out, "nothing was changed") {
				t.Fatalf("err=%v\n%s", err, out)
			}
			if updated(dir) {
				t.Fatal("the new version was fetched although no copy was made")
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "backups", "*")); len(left) > 0 {
				t.Fatalf("a broken copy was left behind: %v", left)
			}
			if out, err := run("--yes", "--no-backup"); err != nil || !updated(dir) {
				t.Fatalf("--no-backup: %v\n%s", err, out)
			}
		})
	}
	t.Run("the folder cannot be reached", func(t *testing.T) {
		dir, run := updateBed(t, map[string]string{"sqlite3": good})
		os.WriteFile(filepath.Join(dir, ".env"), []byte("PIXELHOP_DATA=/nowhere/data\nHELINK_URL=x\n"), 0o600)
		if out, err := run("--yes"); err == nil || updated(dir) {
			t.Fatalf("went on without the database: %v\n%s", err, out)
		}
	})
	t.Run("docker, sqlite3 fails", func(t *testing.T) {
		dir, run := updateBed(t, map[string]string{"sqlite3": `echo "Error: unable to open $1" >&2; exit 1`})
		os.WriteFile(filepath.Join(dir, ".env"), []byte("PIXELHOP_DATA=/data\nHELINK_URL=x\n"), 0o600)
		os.WriteFile(filepath.Join(dir, "compose.local.yml"), []byte("      - \""+dir+"/data:/data\"\n"), 0o600)
		if out, err := run("--yes"); err == nil || updated(dir) || !strings.Contains(out, dir+"/data/pixelhop.db") {
			t.Fatalf("%v\n%s", err, out)
		}
		// Without that file /data is a folder of this computer, and here there is none.
		os.Remove(filepath.Join(dir, "compose.local.yml"))
		if out, err := run("--yes"); err == nil || updated(dir) {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("sqlite3 works", func(t *testing.T) {
		dir, run := updateBed(t, map[string]string{"sqlite3": good})
		if out, err := run("--yes"); err != nil || !updated(dir) {
			t.Fatalf("%v\n%s", err, out)
		}
		left, _ := filepath.Glob(filepath.Join(dir, "backups", "pixelhop-*.db"))
		if len(left) != 1 {
			t.Fatalf("copies: %v", left)
		}
		if st, _ := os.Stat(left[0]); st.Mode().Perm() != 0o600 {
			t.Errorf("the copy can be read by others: %v", st.Mode())
		}
	})
}

// Without sqlite3 the files are copied as they are. What was saved last is in the -wal file.
func TestUpdateCopiesTheWalFileToo(t *testing.T) {
	dir, run := updateBed(t, nil)
	out, err := run("--yes")
	if err != nil || !updated(dir) {
		t.Fatalf("%v\n%s", err, out)
	}
	for suffix, want := range map[string]string{".db": "the database", ".db-wal": "saved last"} {
		f, _ := filepath.Glob(filepath.Join(dir, "backups", "pixelhop-*"+suffix))
		if len(f) != 1 {
			t.Fatalf("no copy of the %s file: %v\n%s", suffix, f, out)
		}
		if b, _ := os.ReadFile(f[0]); string(b) != want {
			t.Errorf("%s holds %q", f[0], b)
		}
	}
}

// Joining a hub changes how people sign in, so install.sh copies the database first and stops when it cannot.
func TestJoiningAHubNeedsACopyOfTheDatabase(t *testing.T) {
	script, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	good := `case "$2" in .backup*) f="${2#.backup \'}"; echo copy > "${f%\'}" ;; *) echo ok ;; esac`
	for _, x := range []struct {
		name, sqlite string
		docker, ok   bool
	}{
		{"copied", good, false, true},
		{"copied from docker", good, true, true},
		{"sqlite3 fails", `echo "Error: disk is full" >&2; exit 1`, false, false},
		{"sqlite3 fails, docker", `echo "Error: disk is full" >&2; exit 1`, true, false},
		{"no sqlite3", "", false, true},
	} {
		t.Run(x.name, func(t *testing.T) {
			tools := map[string]string{"go": `[ "$1" = version ] && echo "go version go1.27.5 linux/amd64"; exit 0`, "curl": "exit 1"}
			if x.sqlite != "" {
				tools["sqlite3"] = x.sqlite
			}
			dir, _ := updateBed(t, tools)
			bin := filepath.Join(filepath.Dir(dir), "bin")
			for _, n := range []string{"df", "awk", "tail", "cut", "tr", "id", "uname", "mv", "ls", "mktemp", "basename", "od", "wc", "touch", "sort"} {
				if p, err := exec.LookPath(n); err == nil {
					os.Symlink(p, filepath.Join(bin, n))
				}
			}
			os.WriteFile(filepath.Join(dir, "install.sh"), script, 0o755)
			env := "PIXELHOP_DATA=" + dir + "/data\n"
			if x.docker {
				env = "PIXELHOP_DATA=/data\n"
				os.WriteFile(filepath.Join(dir, "compose.local.yml"), []byte("      - \""+dir+"/data:/data\"\n"), 0o600)
			}
			os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600)
			c := exec.Command("bash", "install.sh", "-y", "--no-star", "--run", "none", "--data", dir+"/data", "--port", "8696",
				"--hub", "existing", "--hub-url", "https://hub.example.test", "--hub-secret", strings.Repeat("s", 40))
			c.Dir, c.Env = dir, append(os.Environ(), "PATH="+bin, "HOME="+filepath.Dir(dir))
			b, err := c.CombinedOutput()
			now, _ := os.ReadFile(filepath.Join(dir, ".env"))
			copies, _ := filepath.Glob(filepath.Join(dir, "backups", "*.db"))
			joined := strings.Contains(string(now), "HELINK_URL")
			// The self-test at the end cannot pass with a stand-in for go, so the exit code says nothing here.
			if x.ok && (!joined || len(copies) != 1) {
				t.Errorf("err %v, joined %v, copies %v\n%s", err, joined, copies, b)
			}
			if !x.ok && (err == nil || string(now) != env || len(copies) != 0 || !strings.Contains(string(b), "did not join the hub")) {
				t.Errorf("went on without a copy: err %v, copies %v, .env:\n%s\n%s", err, copies, now, b)
			}
			if wal, _ := filepath.Glob(filepath.Join(dir, "backups", "*.db-wal")); x.sqlite == "" && len(wal) != 1 {
				t.Error("the -wal file was not copied")
			}
		})
	}
}
