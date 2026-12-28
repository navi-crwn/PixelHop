package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// update.sh and install.sh may say "nothing to copy" only when that is certain: the folder is known, can be
// looked into and holds no database. In .env a docker install has the path inside the container.
func TestScriptsFindTheDatabase(t *testing.T) {
	mount := func(from string) string { return "    volumes:\n      - " + from + "\n" }
	for _, x := range []struct {
		name, env, compose string // DIR is the folder of the install, OUT one outside it
		at                 string // the database is in this folder; empty: there is none
		copied, goesOn     bool
		says               string
	}{
		{"docker path, no compose.local.yml", "PIXELHOP_DATA=/data", "", "", false, false, "/data/pixelhop.db"},
		{"docker volume", "PIXELHOP_DATA=/data", mount("pixelhop-data:/data"), "", false, false, "/data/pixelhop.db"},
		{"docker volume in quotes", "PIXELHOP_DATA=/data", mount(`"pixelhop-data:/data"`), "", false, false, "pixelhop-data/pixelhop.db"},
		{"docker folder", "PIXELHOP_DATA=/data", mount(`"OUT:/data"`), "OUT", true, true, "copied to"},
		{"docker relative folder", "PIXELHOP_DATA=/data", mount(`"./d:/data"`), "DIR/d", true, true, "copied to"},
		{"docker, no setting", "X=y", mount(`"OUT:/data"`), "OUT", true, true, "copied to"},
		{"docker, setting of .env.example", "PIXELHOP_DATA=./data", mount(`"OUT:/data"`), "OUT", true, true, "copied to"},
		{"docker, never started", "PIXELHOP_DATA=/data", mount(`"DIR/data:/data"`), "", false, true, "nothing to copy"},
		{"docker, a folder elsewhere without a database", "PIXELHOP_DATA=/data", mount(`"OUT:/data"`), "", false, false, "on another disk"},
		{"a folder elsewhere without a database", "PIXELHOP_DATA=OUT", "", "", false, false, "on another disk"},
		{"no setting", "X=y", "", "DIR/data", true, true, "copied to"},
		{"empty setting", "PIXELHOP_DATA=", "", "DIR/data", true, true, "copied to"},
		{"absolute path", "PIXELHOP_DATA=OUT", "", "OUT", true, true, "copied to"},
		{"relative path", "PIXELHOP_DATA=files/db", "", "DIR/files/db", true, true, "copied to"},
		{"never started", "PIXELHOP_DATA=./data", "", "", false, true, "nothing to copy"},
		{"folder cannot be reached", "PIXELHOP_DATA=/nowhere/data", "", "", false, false, "/nowhere/data/pixelhop.db"},
	} {
		// bed is an install with the database where the case wants it.
		bed := func(t *testing.T) (dir string, run func(args ...string) (string, error)) {
			dir, run = updateBed(t, map[string]string{"docker": "exit 0", "curl": "exit 1",
				"go": `[ "$1" = version ] && echo "go version go1.27.5 linux/amd64"; exit 0`})
			out := filepath.Join(filepath.Dir(dir), "out")
			fill := strings.NewReplacer("DIR", dir, "OUT", out)
			os.RemoveAll(filepath.Join(dir, "data"))
			os.MkdirAll(filepath.Join(dir, "data"), 0o755)
			os.MkdirAll(out, 0o755)
			if x.at != "" {
				os.MkdirAll(fill.Replace(x.at), 0o755)
				os.WriteFile(filepath.Join(fill.Replace(x.at), "pixelhop.db"), []byte("the database"), 0o600)
			}
			os.WriteFile(filepath.Join(dir, ".env"), []byte(fill.Replace(x.env)+"\n"), 0o600)
			if x.compose != "" {
				os.WriteFile(filepath.Join(dir, "compose.local.yml"), []byte(fill.Replace(x.compose)), 0o600)
			}
			return dir, run
		}
		check := func(t *testing.T, dir, out string, wentOn bool) {
			t.Helper()
			copies, _ := filepath.Glob(filepath.Join(dir, "backups", "*.db"))
			if wentOn != x.goesOn || (len(copies) == 1) != x.copied || !strings.Contains(out, x.says) {
				t.Errorf("went on: %v, copies: %v\n%s", wentOn, copies, out)
			}
			if !x.goesOn && strings.Contains(out, "nothing to copy") {
				t.Errorf("says there is nothing to copy without knowing it\n%s", out)
			}
		}
		t.Run("update, "+x.name, func(t *testing.T) {
			dir, run := bed(t)
			out, _ := run("--yes")
			check(t, dir, out, updated(dir))
			if !x.goesOn {
				if out, _ := run("--yes", "--no-backup"); !updated(dir) {
					t.Errorf("--no-backup did not go on\n%s", out)
				}
			}
		})
		t.Run("join, "+x.name, func(t *testing.T) {
			dir, _ := bed(t)
			b, _ := runScript(t, dir, "install.sh", "-y", "--no-star", "--run", "none", "--port", "8796",
				"--hub", "existing", "--hub-url", "https://hub.example.test", "--hub-secret", strings.Repeat("s", 40))
			env, _ := os.ReadFile(filepath.Join(dir, ".env"))
			check(t, dir, b, strings.Contains(string(env), "HELINK_URL"))
		})
	}
}

// runScript runs one of the scripts of this repository in an install made by updateBed.
func runScript(t *testing.T, dir, name string, args ...string) (string, error) {
	t.Helper()
	script, err := os.ReadFile("../../" + name)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(dir)
	for _, n := range []string{"df", "awk", "tail", "cut", "tr", "id", "uname", "mv", "ls", "mktemp", "basename", "od", "wc", "touch", "sort", "stat", "chown", "find", "xargs", "rmdir"} {
		if p, err := exec.LookPath(n); err == nil {
			os.Symlink(p, filepath.Join(root, "bin", n))
		}
	}
	os.WriteFile(filepath.Join(dir, name), script, 0o755)
	c := exec.Command("bash", append([]string{name}, args...)...)
	c.Dir, c.Env = dir, append(os.Environ(), "PATH="+filepath.Join(root, "bin"), "HOME="+root)
	b, err := c.CombinedOutput()
	return string(b), err
}

// uninstall.sh ended without a word when it could not tell which folder /data is. It must finish, and with
// --purge delete only a folder it is sure about.
func TestUninstallNamesTheRightFolder(t *testing.T) {
	for _, x := range []struct {
		name, env, compose string
		gone               bool
		says               string
	}{
		{"plain", "PIXELHOP_DATA=./data", "", true, "Removed"},
		{"no setting", "X=y", "", true, "Removed"},
		{"docker folder", "PIXELHOP_DATA=/data", "      - \"DIR/data:/data\"\n", true, "Removed"},
		{"docker path, no compose.local.yml", "PIXELHOP_DATA=/data", "", false, "Your data was not deleted"},
		{"docker volume", "PIXELHOP_DATA=/data", "      - pixelhop-data:/data\n", false, "Your data was not deleted"},
	} {
		t.Run(x.name, func(t *testing.T) {
			dir, _ := updateBed(t, map[string]string{"docker": "exit 0"})
			os.WriteFile(filepath.Join(dir, ".env"), []byte(x.env+"\n"), 0o600)
			if x.compose != "" {
				os.WriteFile(filepath.Join(dir, "compose.local.yml"), []byte(strings.ReplaceAll(x.compose, "DIR", dir)), 0o600)
			}
			out, err := runScript(t, dir, "uninstall.sh", "--purge", "--yes")
			_, statErr := os.Stat(filepath.Join(dir, "data", "pixelhop.db"))
			if err != nil || (statErr != nil) != x.gone || !strings.Contains(out, x.says) || !strings.Contains(out, "Done") {
				t.Errorf("err %v, data gone %v\n%s", err, statErr != nil, out)
			}
		})
	}
}

// A new docker install must be able to write its database, and .env.example's ./data must be the mounted folder.
func TestDockerInstallCanWriteItsData(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	image := read("Dockerfile")
	image = image[strings.LastIndex(image, "\nFROM "):]
	for _, want := range []string{"\nCOPY --from=build --chown=65532:65532 /data /data\n", "\nWORKDIR /\n", "\nVOLUME /data\n"} {
		if !strings.Contains(image, want) {
			t.Errorf("the image lacks %q", strings.TrimSpace(want))
		}
	}
	if !strings.Contains(read("install.sh"), "\n    user: \"$RUN_AS\"\n") {
		t.Error("compose.local.yml does not say whose files the container writes")
	}
}
