package db

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var ErrNotFound = errors.New("not found")

type Image struct {
	ID         string
	UserID     sql.NullInt64
	AlbumID    sql.NullString
	OwnerToken string
	Title      string
	OrigName   string
	Mime       string
	Ext        string
	Size       int64
	Width      int
	Height     int
	SHA256     string
	Color      string
	Backend    string
	KeyFull    string
	KeyThumb   string
	Views      int64
	LastViewed int64
	IP         string
	Hidden     bool
	CreatedAt  int64
	ExpiresAt  int64
	Listed     bool   // shown on the owner's public profile
	Alt        string // description for screen readers and embeds
	Stripped   string // kinds of metadata removed on upload: "gps,camera,date"
	Private    bool   // only the owner (and admins) can see it
	PassHash   string // "" or a password visitors must enter
	Position   int    // order inside its album
	// HiddenReason says why Hidden is set: "suspended" (owner's account) or
	// "moderation" (an admin removed this image). "" when not hidden.
	HiddenReason   string
	ContentWarning string // none | sensitive | adult
	WarningReason  string
	WarningLocked  bool   // a moderator set the warning: the owner cannot change it
	Tags           string // ",beach,sunset," (see SetImageTags); TagList splits it
}

// TagList is the file's tags in the order they were saved.
func (im *Image) TagList() []string { return splitTags(im.Tags) }

// Kind is "image", "video" or "pdf".
func (im *Image) Kind() string {
	switch {
	case strings.HasPrefix(im.Mime, "video/"):
		return "video"
	case im.Mime == "application/pdf":
		return "pdf"
	}
	return "image"
}

// IsImage reports whether the file is a picture (the transforms, studio and
// embed codes only make sense for those).
func (im *Image) IsImage() bool { return im.Kind() == "image" }

// Locked reports whether visitors need a password (or must be the owner).
func (im *Image) Locked() bool { return im.Private || im.PassHash != "" }

// Label is what a screen reader says for the picture: never empty, because it is often all a link holds.
func (im *Image) Label() string {
	return cmp.Or(im.Alt, im.Title, im.ID)
}

func (im *Image) IsAdult() bool     { return im.ContentWarning == "adult" }
func (im *Image) IsSensitive() bool { return im.ContentWarning == "sensitive" }
func (im *Image) HasWarning() bool  { return im.IsAdult() || im.IsSensitive() }

const imageCols = `id,user_id,album_id,owner_token,title,orig_name,mime,ext,size,width,height,sha256,color,
backend,key_full,key_thumb,views,last_viewed,ip,hidden,created_at,expires_at,listed,
alt,stripped,private,pass_hash,position,hidden_reason,content_warning,warning_reason,tags,warning_locked`

func scanImage(row interface{ Scan(...any) error }) (*Image, error) {
	var im Image
	err := row.Scan(&im.ID, &im.UserID, &im.AlbumID, &im.OwnerToken, &im.Title, &im.OrigName, &im.Mime, &im.Ext,
		&im.Size, &im.Width, &im.Height, &im.SHA256, &im.Color, &im.Backend, &im.KeyFull, &im.KeyThumb,
		&im.Views, &im.LastViewed, &im.IP, &im.Hidden, &im.CreatedAt, &im.ExpiresAt, &im.Listed,
		&im.Alt, &im.Stripped, &im.Private, &im.PassHash, &im.Position, &im.HiddenReason,
		&im.ContentWarning, &im.WarningReason, &im.Tags, &im.WarningLocked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &im, err
}

func (d *DB) InsertImage(ctx context.Context, im *Image) error {
	if im.CreatedAt == 0 {
		im.CreatedAt = now()
	}
	if im.ContentWarning == "" {
		im.ContentWarning = "none"
	}
	_, err := d.ExecContext(ctx, `INSERT INTO images (`+imageCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		im.ID, im.UserID, im.AlbumID, im.OwnerToken, im.Title, im.OrigName, im.Mime, im.Ext, im.Size, im.Width, im.Height,
		im.SHA256, im.Color, im.Backend, im.KeyFull, im.KeyThumb, im.Views, im.LastViewed, im.IP, im.Hidden,
		im.CreatedAt, im.ExpiresAt, im.Listed, im.Alt, im.Stripped, im.Private, im.PassHash, im.Position, im.HiddenReason,
		im.ContentWarning, im.WarningReason, im.Tags, im.WarningLocked)
	return err
}

func (d *DB) Image(ctx context.Context, id string) (*Image, error) {
	return scanImage(d.QueryRowContext(ctx, `SELECT `+imageCols+` FROM images WHERE id=?`, id))
}

// SameUpload finds an earlier upload that is just what storing want would make, so re-uploading a file
// returns the existing link instead of storing it twice: the same bytes and owner, and the same choices. With
// other choices the old link would not do what was asked for: stay after the time picked, be private or have
// a password, miss from the album. want is a new upload, so public and without a password.
func (d *DB) SameUpload(ctx context.Context, want *Image) (*Image, error) {
	if !want.UserID.Valid || want.ExpiresAt != 0 {
		return nil, ErrNotFound // guests get a fresh link (and delete token) every time
	}
	return scanImage(d.QueryRowContext(ctx, `SELECT `+imageCols+` FROM images
		WHERE sha256=? AND user_id=? AND hidden=0 AND expires_at=0 AND private=0 AND pass_hash='' AND listed=?
		AND COALESCE(album_id,'')=? AND content_warning=? AND warning_reason=? AND (?='' OR alt=?) ORDER BY created_at LIMIT 1`,
		want.SHA256, want.UserID.Int64, want.Listed, want.AlbumID.String, want.ContentWarning, want.WarningReason, want.Alt, want.Alt))
}

// ImageForSharing finds a stored picture with the same bytes (SHA-256) in the same storage backend, whoever
// owns it, so a new upload of those bytes can point at the file already stored instead of storing it again.
// Pictures only (a video's file is replaced when it is optimised), and not one in the trash or hidden.
func (d *DB) ImageForSharing(ctx context.Context, sha, backend string) (*Image, error) {
	return scanImage(d.QueryRowContext(ctx, `SELECT `+imageCols+` FROM images
		WHERE sha256=? AND backend=? AND hidden=0 AND mime LIKE 'image/%' ORDER BY created_at LIMIT 1`, sha, backend))
}

// CountKeyRefs reports how many images point at a storage key; dedupe across
// users can share one stored object, which must outlive all its references.
// A failed count is an error, never 0: a caller that deletes the object on "nobody points at it" must not
// do so because the question could not be answered.
func (d *DB) CountKeyRefs(ctx context.Context, key string) (int, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM images WHERE key_full=?`, key).Scan(&n)
	return n, err
}

// sortColumns are the columns the file list can be sorted by, by the name the address uses.
var sortColumns = map[string]string{
	"name":  "COALESCE(NULLIF(title, ''), orig_name, id) COLLATE NOCASE",
	"size":  "size",
	"type":  "mime",
	"dims":  "width*height",
	"date":  "created_at",
	"views": "views",
}

type ImageQuery struct {
	UserID      int64  // 0 = any
	AlbumID     string // "" = any
	Search      string
	Listed      bool   // only images shown on the owner's profile (and still live)
	PublicOwner bool   // only images whose owner shows their profile
	Sort        string // new | old | views | size
	Kind        string // "" = any | image | video | pdf
	Trash       bool   // only files in the trash (default: none of them)
	// Embeddable: only files another site may show without a check: not hidden, not private, no
	// password, no expiry date, no content warning (own or the album's). What a bio page can embed.
	Embeddable bool
	Tag        string // only files with this tag
	// Dir is "asc" or "desc" for a column sort (name, size, type, dims, date, views); "" keeps each sort's
	// own direction. NoAlbum keeps only files in no album.
	Dir     string
	NoAlbum bool
	// NotAlbum leaves out the files of this album (the album editor's "add files" picker).
	NotAlbum string
	All      bool // every row: no limit, no offset
	Limit    int
	Offset   int
}

// albumOrder is the order inside an album. Files uploaded together share position and second, so the row
// number settles it: the order must be the same on every page and in the ZIP.
const albumOrder = "position ASC, created_at ASC, rowid ASC"

func (d *DB) Images(ctx context.Context, q ImageQuery) ([]*Image, int, error) {
	var where []string
	var args []any
	if q.Trash {
		where = append(where, "deleted_at>0")
	} else {
		where = append(where, "deleted_at=0")
	}
	if q.UserID > 0 {
		where = append(where, "user_id=?")
		args = append(args, q.UserID)
	}
	if q.AlbumID != "" {
		where = append(where, "album_id=?")
		args = append(args, q.AlbumID)
	}
	if q.NoAlbum {
		where = append(where, "album_id IS NULL")
	}
	if q.NotAlbum != "" {
		where = append(where, "(album_id IS NULL OR album_id<>?)")
		args = append(args, q.NotAlbum)
	}
	if q.Listed {
		where = append(where, "listed=1 AND hidden=0 AND private=0 AND pass_hash='' AND (expires_at=0 OR expires_at>?) AND content_warning='none' AND NOT EXISTS (SELECT 1 FROM albums WHERE albums.id=images.album_id AND albums.content_warning<>'none')")
		args = append(args, now())
	}
	if q.PublicOwner {
		where = append(where, "user_id IN (SELECT id FROM users WHERE show_owner=1 AND status='active')")
	}
	if q.Embeddable {
		where = append(where, "hidden=0 AND private=0 AND pass_hash='' AND expires_at=0 AND content_warning='none' AND NOT EXISTS (SELECT 1 FROM albums WHERE albums.id=images.album_id AND albums.content_warning<>'none')")
	}
	switch q.Kind {
	case "video":
		where = append(where, "mime LIKE 'video/%'")
	case "pdf":
		where = append(where, "mime='application/pdf'")
	case "image":
		where = append(where, "mime NOT LIKE 'video/%' AND mime<>'application/pdf'")
	}
	if t := CleanTags([]string{q.Tag}); len(t) == 1 {
		where = append(where, "tags LIKE ?")
		args = append(args, "%,"+t[0]+",%")
	}
	if s := strings.TrimSpace(q.Search); s != "" {
		// ESCAPE makes the \% and \_ below literal: without it a search for "my_file" matched "myXfile" too.
		where = append(where, `(id LIKE ? ESCAPE '\' OR title LIKE ? ESCAPE '\' OR orig_name LIKE ? ESCAPE '\' OR tags LIKE ? ESCAPE '\')`)
		esc := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
		like, tagLike := "%"+esc.Replace(s)+"%", "%"+esc.Replace(s)+"%"
		if t := strings.TrimRight(s, "-"); t != "" {
			tagLike = "%" + esc.Replace(t) + "%" // no tag ends in a dash, but one copied from an old list may
		}
		args = append(args, like, like, like, tagLike)
	}
	w := ""
	if len(where) > 0 {
		w = " WHERE " + strings.Join(where, " AND ")
	}
	order := map[string]string{"old": "created_at ASC", "views": "views DESC", "size": "size DESC", "album": albumOrder}[q.Sort]
	// A column sort: a fixed list of columns, so nothing from the address reaches the SQL text.
	if col, ok := sortColumns[q.Sort]; ok && (q.Dir == "asc" || q.Dir == "desc") {
		order = col + " " + strings.ToUpper(q.Dir) + ", created_at DESC, id"
	}
	if order == "" {
		order = "created_at DESC"
	}
	var total int
	if err := d.QueryRowContext(ctx, `SELECT COUNT(*) FROM images`+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if q.All {
		q.Limit, q.Offset = -1, 0
	} else if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 60
	}
	rows, err := d.QueryContext(ctx, `SELECT `+imageCols+` FROM images`+w+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*Image
	for rows.Next() {
		im, err := scanImage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, im)
	}
	return out, total, rows.Err()
}

func (d *DB) DeleteImage(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, `DELETE FROM images WHERE id=?`, id)
	return err
}

// SetImageHidden removes an image from view (moderation) or brings it back. A file brought back
// while it is in the trash stays hidden as trash until its owner restores it, and one of a suspended account
// until the suspension ends.
func (d *DB) SetImageHidden(ctx context.Context, id string, hidden bool) error {
	if hidden {
		_, err := d.ExecContext(ctx, `UPDATE images SET hidden=1, hidden_reason='moderation' WHERE id=?`, id)
		return err
	}
	const suspended = `EXISTS(SELECT 1 FROM users WHERE users.id=images.user_id AND users.status='suspended')`
	_, err := d.ExecContext(ctx, `UPDATE images SET hidden=(deleted_at>0 OR `+suspended+`),
		hidden_reason=CASE WHEN `+suspended+` THEN 'suspended' WHEN deleted_at>0 THEN 'trash' ELSE '' END WHERE id=?`, id)
	return err
}

// ModeratedMark is the warning a moderator set on this member's file with the same bytes: uploading the file
// again does not get rid of it.
func (d *DB) ModeratedMark(ctx context.Context, sha string, userID sql.NullInt64) (warning, reason string, locked bool) {
	if !userID.Valid {
		return
	}
	err := d.QueryRowContext(ctx, `SELECT content_warning,warning_reason FROM images
		WHERE sha256=? AND user_id=? AND warning_locked=1 ORDER BY content_warning LIMIT 1`, sha, userID.Int64).Scan(&warning, &reason)
	return warning, reason, err == nil
}

// SetImageWarning is a moderator's decision: a mark stays until a moderator takes it off ("none"), after which
// the owner chooses again. An owner's own choice is saved by UpdateImageMeta.
func (d *DB) SetImageWarning(ctx context.Context, id, warning, reason string) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET content_warning=?, warning_reason=?, warning_locked=? WHERE id=?`, warning, reason, warning != "none", id)
	return err
}

// SetAlbumWarning is the same for an album. A file that leaves an album marked this way keeps the mark (see the
// triggers in db.go).
func (d *DB) SetAlbumWarning(ctx context.Context, id, warning, reason string) error {
	_, err := d.ExecContext(ctx, `UPDATE albums SET content_warning=?, warning_reason=?, warning_locked=? WHERE id=?`, warning, reason, warning != "none", id)
	return err
}

// SuspendUserImages takes a suspended account's images offline. Images
// moderation already removed keep their reason.
func (d *DB) SuspendUserImages(ctx context.Context, userID int64) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET hidden=1, hidden_reason='suspended' WHERE user_id=? AND hidden=0`, userID)
	return err
}

// RestoreUserImages brings back only the images hidden by a suspension;
// anything moderation removed stays hidden.
func (d *DB) RestoreUserImages(ctx context.Context, userID int64) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET hidden=(deleted_at>0),
		hidden_reason=CASE WHEN deleted_at>0 THEN 'trash' ELSE '' END WHERE user_id=? AND hidden=1 AND hidden_reason='suspended'`, userID)
	return err
}

// SetImageOwner moves an image to another account.
func (d *DB) SetImageOwner(ctx context.Context, id string, userID int64) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET user_id=?, album_id=NULL, listed=0 WHERE id=?`, userID, id)
	return err
}

// SetAlbumOwner moves an album and everything in it to another account.
func (d *DB) SetAlbumOwner(ctx context.Context, id string, userID int64) error {
	if _, err := d.ExecContext(ctx, `UPDATE images SET user_id=?, listed=0 WHERE album_id=?`, userID, id); err != nil {
		return err
	}
	_, err := d.ExecContext(ctx, `UPDATE albums SET user_id=? WHERE id=?`, userID, id)
	return err
}

// UpdateImageMeta saves the fields an owner can edit after upload.
func (d *DB) UpdateImageMeta(ctx context.Context, im *Image) error {
	if im.ContentWarning == "" {
		im.ContentWarning = "none"
	}
	_, err := d.ExecContext(ctx, `UPDATE images SET title=?, alt=?, listed=?, private=?, pass_hash=?, album_id=?, position=?,
		content_warning=CASE WHEN warning_locked THEN content_warning ELSE ? END, warning_reason=CASE WHEN warning_locked THEN warning_reason ELSE ? END WHERE id=?`,
		im.Title, im.Alt, im.Listed, im.Private, im.PassHash, im.AlbumID, im.Position, im.ContentWarning, im.WarningReason, im.ID)
	return err
}

func (d *DB) SetImageListed(ctx context.Context, id string, listed bool) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET listed=? WHERE id=?`, listed, id)
	return err
}

func (d *DB) SetImageTitle(ctx context.Context, id, title string) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET title=? WHERE id=?`, title, id)
	return err
}

func (d *DB) AddView(ctx context.Context, id string) {
	d.ExecContext(ctx, `UPDATE images SET views=views+1, last_viewed=? WHERE id=?`, now(), id)
}

// ExpiredImages lists images past their expiry date, or (when inactiveDays>0)
// images nobody has viewed for that many days.
func (d *DB) ExpiredImages(ctx context.Context, inactiveDays int, limit int) ([]*Image, error) {
	t := now()
	q := `SELECT ` + imageCols + ` FROM images WHERE (expires_at > 0 AND expires_at <= ?)`
	args := []any{t}
	if inactiveDays > 0 {
		cut := t - int64(inactiveDays)*86400
		q += ` OR (MAX(last_viewed, created_at) < ?)`
		args = append(args, cut)
	}
	rows, err := d.QueryContext(ctx, q+` LIMIT ?`, append(args, limit)...)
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

func (d *DB) UserStorage(ctx context.Context, userID int64) (bytes int64, count int) {
	d.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0), COUNT(*) FROM images WHERE user_id=?`, userID).Scan(&bytes, &count)
	return
}

// UserSummary is the at-a-glance numbers on a member's dashboard.
type UserSummary struct {
	Images, Videos, PDFs int
	Views                int64
	Albums               int
	Listed               int
	Week                 int // files uploaded in the last 7 days
}

func (d *DB) UserSummary(ctx context.Context, userID int64) (s UserSummary) {
	d.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(mime NOT LIKE 'video/%' AND mime<>'application/pdf'),0),
		COALESCE(SUM(mime LIKE 'video/%'),0),
		COALESCE(SUM(mime='application/pdf'),0),
		COALESCE(SUM(views),0),
		COALESCE(SUM(listed),0),
		COALESCE(SUM(created_at>?),0)
		FROM images WHERE user_id=? AND deleted_at=0`, now()-7*86400, userID).Scan(&s.Images, &s.Videos, &s.PDFs, &s.Views, &s.Listed, &s.Week)
	d.QueryRowContext(ctx, `SELECT COUNT(*) FROM albums WHERE user_id=?`, userID).Scan(&s.Albums)
	return
}

// ---- albums ----

type Album struct {
	ID             string
	UserID         sql.NullInt64
	Title          string
	OwnerToken     string
	CreatedAt      int64
	CoverID        string
	Description    string
	ContentWarning string // none | sensitive | adult
	WarningReason  string
	WarningLocked  bool // a moderator set the warning: the owner cannot change it
	// AdminNote is what the uploader wrote "for the admin" with a ticket. The
	// owner and the moderators see it; the shared page never shows it.
	AdminNote string
	// KeepEmpty is set on albums the owner made on purpose: they stay when their last file goes.
	// Albums made along the way (an upload of several files, a ticket) are removed once empty.
	KeepEmpty bool
}

func (a *Album) IsAdult() bool     { return a.ContentWarning == "adult" }
func (a *Album) IsSensitive() bool { return a.ContentWarning == "sensitive" }
func (a *Album) HasWarning() bool  { return a.IsAdult() || a.IsSensitive() }

func (d *DB) InsertAlbum(ctx context.Context, a *Album) error {
	a.CreatedAt = now()
	if a.ContentWarning == "" {
		a.ContentWarning = "none"
	}
	_, err := d.ExecContext(ctx, `INSERT INTO albums (id,user_id,title,owner_token,created_at,cover_id,description,content_warning,warning_reason) VALUES (?,?,?,?,?,?,?,?,?)`,
		a.ID, a.UserID, a.Title, a.OwnerToken, a.CreatedAt, a.CoverID, a.Description, a.ContentWarning, a.WarningReason)
	if err == nil && a.KeepEmpty {
		_, err = d.ExecContext(ctx, `INSERT OR IGNORE INTO album_keep (album_id) VALUES (?)`, a.ID)
	}
	return err
}

func (d *DB) Album(ctx context.Context, id string) (*Album, error) {
	var a Album
	err := d.QueryRowContext(ctx, `SELECT id,user_id,title,owner_token,created_at,cover_id,description,content_warning,warning_reason,warning_locked,admin_note,EXISTS(SELECT 1 FROM album_keep WHERE album_id=albums.id) FROM albums WHERE id=?`, id).
		Scan(&a.ID, &a.UserID, &a.Title, &a.OwnerToken, &a.CreatedAt, &a.CoverID, &a.Description, &a.ContentWarning, &a.WarningReason, &a.WarningLocked, &a.AdminNote, &a.KeepEmpty)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &a, err
}

func (d *DB) UpdateAlbum(ctx context.Context, a *Album) error {
	if a.ContentWarning == "" {
		a.ContentWarning = "none"
	}
	_, err := d.ExecContext(ctx, `UPDATE albums SET title=?, cover_id=?, description=?,
		content_warning=CASE WHEN warning_locked THEN content_warning ELSE ? END, warning_reason=CASE WHEN warning_locked THEN warning_reason ELSE ? END, admin_note=? WHERE id=?`,
		a.Title, a.CoverID, a.Description, a.ContentWarning, a.WarningReason, a.AdminNote, a.ID)
	return err
}

// Albums lists someone's albums, newest first, with how many files each has (as My files counts them: not the
// ones in the trash) and a cover that can be shown: the chosen one, or else the first file not hidden.
func (d *DB) Albums(ctx context.Context, userID int64) ([]AlbumRow, error) {
	rows, err := d.QueryContext(ctx, `SELECT a.id, a.title,
		COALESCE((SELECT id FROM images WHERE id=a.cover_id AND album_id=a.id AND hidden=0), ''), a.created_at, COUNT(i.id),
		COALESCE((SELECT id FROM images WHERE album_id=a.id AND hidden=0 ORDER BY position, created_at LIMIT 1), '')
		FROM albums a LEFT JOIN images i ON i.album_id=a.id AND i.deleted_at=0 WHERE a.user_id=? GROUP BY a.id ORDER BY a.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlbumRow
	for rows.Next() {
		var r AlbumRow
		if err := rows.Scan(&r.ID, &r.Title, &r.CoverID, &r.CreatedAt, &r.Count, &r.FirstID); err != nil {
			return nil, err
		}
		if r.CoverID == "" {
			r.CoverID = r.FirstID
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type AlbumRow struct {
	ID, Title, CoverID, FirstID string
	CreatedAt                   int64
	Count                       int
}

// NextPosition is the place after the last file of an album.
func (d *DB) NextPosition(ctx context.Context, albumID string) (n int, err error) {
	err = d.QueryRowContext(ctx, `SELECT MAX(COUNT(*), COALESCE(MAX(position)+1, 0)) FROM images WHERE album_id=?`, albumID).Scan(&n)
	return n, err
}

// AlbumOffset is how many files of its album come before im.
func (d *DB) AlbumOffset(ctx context.Context, im *Image) (n int) {
	d.QueryRowContext(ctx, `SELECT COUNT(*) FROM images i, (SELECT position, created_at, rowid AS r FROM images WHERE id=?) x
		WHERE i.album_id=? AND i.deleted_at=0 AND (i.position, i.created_at, i.rowid) < (x.position, x.created_at, x.r)`, im.ID, im.AlbumID.String).Scan(&n)
	return n
}

// OrderAlbum puts the files of an album in the given order. Files that are not in ids (the editor shows a
// big album in parts) keep their order and come after them; ids of other albums are ignored.
func (d *DB) OrderAlbum(ctx context.Context, albumID string, ids []string) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Writing first takes the write lock now; a transaction that starts by reading fails when somebody
	// else writes before its own first change.
	if _, err := tx.ExecContext(ctx, `UPDATE albums SET title=title WHERE id=?`, albumID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, position FROM images WHERE album_id=? ORDER BY `+albumOrder, albumID)
	if err != nil {
		return err
	}
	at := map[string]int{} // where each file is now
	var now []string
	for rows.Next() {
		var id string
		var p int
		if err := rows.Scan(&id, &p); err != nil {
			rows.Close()
			return err
		}
		at[id] = p
		now = append(now, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	pos := 0
	for _, id := range append(append([]string{}, ids...), now...) {
		was, ok := at[id]
		if !ok {
			continue
		}
		delete(at, id)
		if was != pos {
			if _, err := tx.ExecContext(ctx, `UPDATE images SET position=? WHERE id=?`, pos, id); err != nil {
				return err
			}
		}
		pos++
	}
	return tx.Commit()
}

func (d *DB) DeleteAlbum(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, `DELETE FROM albums WHERE id=?`, id) // images stay; album_id is set to NULL
	return err
}

// DeleteEmptyAlbums removes albums with no files left (files in the trash still count), except the ones
// their owner made on purpose (KeepEmpty): those show "No files in this album yet" until the owner
// deletes them.
func (d *DB) DeleteEmptyAlbums(ctx context.Context) {
	d.ExecContext(ctx, `DELETE FROM albums WHERE id NOT IN (SELECT album_id FROM album_keep)
		AND id NOT IN (SELECT album_id FROM images WHERE album_id IS NOT NULL)`)
}

// ---- media optimisation queue ----

func (d *DB) AddMediaJob(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, `INSERT OR IGNORE INTO media_jobs (image_id, created_at) VALUES (?, ?)`, id, time.Now().Unix())
	return err
}

func (d *DB) DoneMediaJob(ctx context.Context, id string) {
	d.ExecContext(ctx, `DELETE FROM media_jobs WHERE image_id=?`, id)
}

func (d *DB) MediaJobPending(ctx context.Context, id string) bool {
	var n int
	d.QueryRowContext(ctx, `SELECT COUNT(*) FROM media_jobs WHERE image_id=?`, id).Scan(&n)
	return n > 0
}

func (d *DB) MediaJobs(ctx context.Context) []string {
	rows, err := d.QueryContext(ctx, `SELECT image_id FROM media_jobs ORDER BY created_at`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}

// ReplaceFile points an image at a new stored file (after optimising it). ErrNotFound means the image was
// deleted, or no longer has the file oldKey, in the meantime: nothing points at the new file then.
func (d *DB) ReplaceFile(ctx context.Context, id, oldKey, key, mime, ext string, size int64, w, h int) error {
	res, err := d.ExecContext(ctx, `UPDATE images SET key_full=?, mime=?, ext=?, size=?, width=?, height=? WHERE id=? AND key_full=?`,
		key, mime, ext, size, w, h, id, oldKey)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrNotFound)
	}
	return nil
}

// TrashImage moves a file to the trash: it is hidden everywhere at once and
// can be restored until PurgeableTrash picks it up a week later. A file that
// was already hidden (moderation, suspension) keeps that reason.
func (d *DB) TrashImage(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET deleted_at=?, hidden=1,
		hidden_reason=CASE WHEN hidden=1 AND hidden_reason<>'' THEN hidden_reason ELSE 'trash' END WHERE id=? AND deleted_at=0`, now(), id)
	return err
}

// untrash takes a file out of the trash; only the trash's own hide is lifted.
const untrash = `deleted_at=0, hidden=CASE WHEN hidden_reason='trash' THEN 0 ELSE hidden END,
	hidden_reason=CASE WHEN hidden_reason='trash' THEN '' ELSE hidden_reason END`

func (d *DB) RestoreImage(ctx context.Context, id string) error {
	_, err := d.ExecContext(ctx, `UPDATE images SET `+untrash+` WHERE id=? AND deleted_at>0`, id)
	return err
}

// RestoreTrash brings every file of one account back from the trash and says how many came back.
func (d *DB) RestoreTrash(ctx context.Context, userID int64) (int64, error) {
	res, err := d.ExecContext(ctx, `UPDATE images SET `+untrash+` WHERE user_id=? AND deleted_at>0`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeletedAt is when a file went to the trash (0 = not in the trash).
func (d *DB) DeletedAt(ctx context.Context, id string) int64 {
	var t int64
	d.QueryRowContext(ctx, `SELECT deleted_at FROM images WHERE id=?`, id).Scan(&t)
	return t
}

func (d *DB) CountTrash(ctx context.Context, userID int64) (n int) {
	d.QueryRowContext(ctx, `SELECT COUNT(*) FROM images WHERE user_id=? AND deleted_at>0`, userID).Scan(&n)
	return
}

// PurgeableTrash lists files that have been in the trash since before the cutoff.
func (d *DB) PurgeableTrash(ctx context.Context, before int64, limit int) ([]*Image, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+imageCols+` FROM images WHERE deleted_at>0 AND deleted_at<=? LIMIT ?`, before, limit)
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

// Trashed reports whether the file is in the trash.
func (d *DB) Trashed(ctx context.Context, id string) bool { return d.DeletedAt(ctx, id) > 0 }
