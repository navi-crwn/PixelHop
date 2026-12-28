package app

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// After an update, update.sh says which version runs: the container must answer with the new one, and a program
// that was started before goes on with the old one until somebody restarts it.
func TestUpdateSaysWhichVersionRuns(t *testing.T) {
	compose := "services:\n  pixelhop:\n    build:\n      args:\n        VERSION: \"old\"\n    ports:\n      - \"127.0.0.1:18945:8080\"\n    volumes:\n      - \"DIR/data:/data\"\n"
	page := `echo "<dt>Version</dt><dd class=\"mono\">$(cat "$HOME/runs")</dd>"`
	for _, x := range []struct {
		name, docker string
		works        bool
		says         string
	}{
		{"new container", `case "$*" in *up*) sed -n 's/.*VERSION: "\(.*\)"/\1/p' compose.local.yml >"$HOME/runs";; esac`, true, "The new version answers on port 18945"},
		{"the old one goes on", "exit 0", false, "does not answer on port 18945"},
	} {
		t.Run(x.name, func(t *testing.T) {
			dir, run := updateBed(t, map[string]string{"docker": x.docker, "curl": page, "sleep": "exit 0"})
			root := filepath.Dir(dir)
			os.WriteFile(filepath.Join(root, "runs"), []byte("old"), 0o600)
			os.WriteFile(filepath.Join(dir, "compose.local.yml"), []byte(strings.ReplaceAll(compose, "DIR", dir)), 0o600)
			out, err := run("--yes")
			if (err == nil) != x.works || !strings.Contains(out, x.says) {
				t.Errorf("err %v\n%s", err, out)
			}
			b, _ := os.ReadFile(filepath.Join(dir, "compose.local.yml"))
			if strings.Contains(string(b), `"old"`) || !strings.Contains(string(b), "18945:8080") {
				t.Errorf("compose.local.yml keeps the version of the day it was written:\n%s", b)
			}
			if st, err := os.Stat(filepath.Join(dir, "compose.local.yml")); err != nil || st.Mode().Perm() != 0o600 {
				t.Error("compose.local.yml has other permissions now")
			}
		})
	}
	t.Run("started by hand", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Skip(err)
		}
		dir, run := updateBed(t, map[string]string{"curl": "exit 1"})
		os.WriteFile(filepath.Join(dir, ".env"), []byte("HELINK_URL=https://hub.example.test\nPIXELHOP_ADDR="+l.Addr().String()+"\n"), 0o600)
		out, err := run("--yes")
		if err != nil || !strings.Contains(out, "The old version still runs") {
			t.Errorf("err %v\n%s", err, out)
		}
		l.Close()
		if out, err := run("--yes"); err != nil || strings.Contains(out, "still runs") || !strings.Contains(out, "Start it:") {
			t.Errorf("nothing runs: err %v\n%s", err, out)
		}
	})
}
