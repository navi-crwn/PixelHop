package db

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// CleanPos is a place in the list of pictures and videos, the oldest first.
type CleanPos struct {
	CreatedAt int64
	ID        string
}

func (p CleanPos) String() string { return strconv.FormatInt(p.CreatedAt, 10) + " " + p.ID }

func ParseCleanPos(s string) CleanPos {
	at, id, _ := strings.Cut(s, " ")
	n, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return CleanPos{CreatedAt: -1}
	}
	return CleanPos{n, id}
}

// MediaAfter lists stored videos and JPEG, PNG and WebP pictures after pos: also hidden ones and those in the trash.
func (d *DB) MediaAfter(ctx context.Context, pos CleanPos, limit int) ([]*Image, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+imageCols+` FROM images
		WHERE (created_at, id) > (?, ?) AND backend<>'remote' AND (mime IN ('image/jpeg','image/png','image/webp') OR mime LIKE 'video/%')
		ORDER BY created_at, id LIMIT ?`, pos.CreatedAt, pos.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Image
	for rows.Next() {
		im, err := scanImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	return out, rows.Err()
}

// OldFile is a file that was replaced by a cleaned one and is deleted a little later.
type OldFile struct {
	Backend, Old, New string
	Size, Was         int64 // bytes of the new and of the old file
	Stripped          string
}

const oldFilePrefix = "clean_media_old:"

// ReplaceCleaned points every row that uses the file f.Old at f.New, and notes in the same step that the old one has to go.
// It says how many rows there were.
func (d *DB) ReplaceCleaned(ctx context.Context, f OldFile) (int64, error) {
	note, err := json.Marshal(f)
	if err != nil {
		return 0, err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE images SET key_thumb=CASE WHEN key_thumb=key_full THEN ? ELSE key_thumb END, key_full=?, size=?, stripped=?
		WHERE key_full=?`, f.New, f.New, f.Size, f.Stripped, f.Old)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key,value) VALUES (?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, oldFilePrefix+f.Old, note); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

// OldFiles are the files that still have to go.
func (d *DB) OldFiles(ctx context.Context) ([]OldFile, error) {
	rows, err := d.QueryContext(ctx, `SELECT value FROM settings WHERE substr(key,1,?)=? ORDER BY key`, len(oldFilePrefix), oldFilePrefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OldFile
	for rows.Next() {
		var note []byte
		var f OldFile
		if err := rows.Scan(&note); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(note, &f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ForgetOldFile is for one that is deleted.
func (d *DB) ForgetOldFile(ctx context.Context, f OldFile) error {
	_, err := d.ExecContext(ctx, `DELETE FROM settings WHERE key=?`, oldFilePrefix+f.Old)
	return err
}
