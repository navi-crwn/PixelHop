package app

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// The control center offers an action only when the manifest names it, so the manifest names exactly what works.
func TestHopManifestNamesWhatWorks(t *testing.T) {
	a, h := ssoApp(t)
	ctx := context.Background()
	u := linked(t, a, "7", "seven@example.com")
	var man struct {
		ContentTypes []struct {
			Type    string   `json:"type"`
			Actions []string `json:"actions"`
		} `json:"content_types"`
		Actions map[string][]string `json:"actions"`
	}
	decode(t, hopGet(t, h, "/hop/manifest").Data, &man)
	named := map[string][]string{"user": man.Actions["user"], "report": man.Actions["report"], "ip": man.Actions["ip"]}
	for _, ct := range man.ContentTypes {
		named[ct.Type] = ct.Actions
	}
	if !slices.Equal(named["ip"], []string{"ban", "unban", "ban_until"}) {
		t.Errorf("actions.ip: %v", named["ip"])
	}

	// every action the control center has a button for
	all := strings.Fields(`activate allow_inbox ban ban_ip cancel close confirm delete delete_notes disable disable_inbox
		dismiss enable escalate export freeze hide investigate lock mark_nsfw mark_sensitive publish purge release_slug
		reopen rescan reset_vault resolve restore revoke_keys revoke_sessions revoke_tokens set_expiry set_quota set_role
		suspend takedown transfer unban unfreeze unhide unmark_nsfw unmark_sensitive unpublish unwatch warn`)
	// answered, but on purpose not named: an album has no hash to block, so taking it down is deleting it, and
	// passing a report on is not built.
	quiet := map[string]bool{"album takedown": true, "report escalate": true}
	n := 0
	works := func(kind, action string) bool {
		n++
		id, path := "x"+strconv.Itoa(n), "" // a fresh thing each time: the action before may have deleted it
		switch kind {
		case "user":
			linked(t, a, id, id+"@example.com")
			path = "/hop/users/" + id + "/actions"
		case "ip":
			path = "/hop/x/ip/actions"
		case "report":
			im := addImage(t, a, u, id)
			rp := &db.Report{ImageID: im.ID, Reason: "other"}
			if err := a.db.InsertReport(ctx, rp); err != nil {
				t.Fatal(err)
			}
			groups, _, err := a.db.ReportGroups(ctx, "open", 1, 0)
			if err != nil || len(groups) == 0 {
				t.Fatalf("report: %v %v", groups, err)
			}
			path = "/hop/reports/" + strconv.FormatInt(groups[0].ID, 10) + "/actions"
		case "image":
			path = "/hop/content/image/" + addImage(t, a, u, id).ID + "/actions"
		case "album":
			if err := a.db.InsertAlbum(ctx, &db.Album{ID: id, UserID: sql.NullInt64{Int64: u.ID, Valid: true}, Title: "Album"}); err != nil {
				t.Fatal(err)
			}
			path = "/hop/content/album/" + id + "/actions"
		}
		rec, _ := hopCall(t, h, "imperium", "POST", path, map[string]any{"action": action, "params": map[string]any{"ip": "203.0.113.9"}})
		if rec.Code == 404 {
			t.Fatalf("%s %s: %s", kind, action, rec.Body.String())
		}
		return !strings.Contains(rec.Body.String(), "unknown_action")
	}
	for kind, acts := range named {
		if len(acts) == 0 {
			t.Errorf("the manifest names no action for %s", kind)
		}
		for _, act := range all {
			if got, want := works(kind, act), slices.Contains(acts, act); got != want && !quiet[kind+" "+act] {
				t.Errorf("%s %s: works %v, named %v", kind, act, got, want)
			}
		}
	}
	for kind, acts := range hopActions { // and none that the list above does not know
		for _, act := range acts {
			if !slices.Contains(all, act) && act != "ban_until" {
				t.Errorf("%s %s is not tried in this test", kind, act)
			}
		}
	}

	// "ban_until" is a promise: a ban with a date ends then, and the list says when.
	end := time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02")
	hopPost(t, h, "/hop/x/ip/actions", map[string]any{"action": "ban", "params": map[string]any{"ip": "198.51.100.4", "expires_at": end}})
	if raw := string(hopGet(t, h, "/hop/x/ip").Data); !strings.Contains(raw, `"expires_at":"`+end) {
		t.Errorf("the list does not show the end %s: %s", end, raw)
	}
}
