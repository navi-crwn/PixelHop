package db

import "testing"

// undoWarningLock takes a database back to before migration 25, so that one and those after it can run again.
func undoWarningLock(t *testing.T, d *DB) {
	t.Helper()
	for _, q := range []string{`DROP TRIGGER image_leaves_marked_album`, `DROP TRIGGER marked_album_goes`,
		`ALTER TABLE images DROP COLUMN warning_locked`, `ALTER TABLE albums DROP COLUMN warning_locked`,
		`ALTER TABLE bans DROP COLUMN until`} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// Warnings moderators set before the lock existed are told from the owners' own by the audit trail.
func TestWarningsFromBeforeAreLockedByTheAuditTrail(t *testing.T) {
	d, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	undoWarningLock(t, d)
	for _, q := range []string{
		`DELETE FROM schema_version WHERE v>=25`,
		`INSERT INTO albums (id,created_at,content_warning) VALUES ('al-mod',1,'adult'),('al-own',1,'adult')`,
		`INSERT INTO images (id,owner_token,mime,ext,size,width,height,sha256,backend,key_full,key_thumb,created_at,content_warning)
			SELECT x,'h','image/png','png',1,1,1,x,'local',x,x||'t',1,w FROM (SELECT 'mod' x,'adult' w UNION SELECT 'own','adult' UNION SELECT 'lifted','sensitive' UNION SELECT 'gone','none')`,
		`INSERT INTO hop_audit (at,action,target) VALUES (1,'content.mark_nsfw','image:mod'),(1,'content.mark_nsfw','image:lifted'),
			(2,'content.unmark_nsfw','image:lifted'),(1,'content.mark_nsfw','image:gone'),(1,'content.mark_sensitive','album:al-mod')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.migrate(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"mod": true, "own": false, "lifted": false, "gone": false} {
		if im, err := d.Image(t.Context(), id); err != nil || im.WarningLocked != want {
			t.Errorf("image %s: locked=%v (%v), want %v", id, im != nil && im.WarningLocked, err, want)
		}
	}
	for id, want := range map[string]bool{"al-mod": true, "al-own": false} {
		if al, err := d.Album(t.Context(), id); err != nil || al.WarningLocked != want {
			t.Errorf("album %s: %v, want %v", id, err, want)
		}
	}
}
