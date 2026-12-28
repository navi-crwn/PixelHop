package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// Albums can be edited after upload: title, description, cover, order,
// adding and removing images, and new albums made from a selection.

// One request names at most this many files. It used to stop quietly after 200.
const (
	albumMaxIDs  = 10000
	albumMaxBody = 1 << 20
	tooManyIDs   = "send at most 10000 ids at once"
)

func (a *App) ownAlbum(w http.ResponseWriter, r *http.Request) (*db.User, *db.Album) {
	u := a.apiUser(w, r)
	if u == nil {
		return nil, nil
	}
	al, err := a.db.Album(r.Context(), r.PathValue("id"))
	if err != nil || !(al.UserID.Valid && al.UserID.Int64 == u.ID || u.IsAdmin()) {
		apiError(w, http.StatusNotFound, a.tr(r, "album not found"))
		return nil, nil
	}
	return u, al
}

func (a *App) albumJSON(r *http.Request, al *db.Album) map[string]any {
	ims, _, _ := a.db.Images(r.Context(), db.ImageQuery{AlbumID: al.ID, Sort: "album", All: true})
	list := make([]map[string]any, 0, len(ims))
	for _, im := range ims {
		list = append(list, a.imageJSON(im))
	}
	return map[string]any{"id": al.ID, "title": al.Title, "description": al.Description, "admin_note": al.AdminNote, "cover_id": al.CoverID,
		"content_warning": al.ContentWarning, "warning_reason": al.WarningReason, "content_warning_locked": al.WarningLocked,
		"url": a.albumURL(al.ID), "created_at": al.CreatedAt, "images": list}
}

func (a *App) apiAlbums(w http.ResponseWriter, r *http.Request) {
	u := a.apiUser(w, r)
	if u == nil {
		return
	}
	rows, err := a.db.Albums(r.Context(), u.ID)
	if err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't list albums"))
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, al := range rows {
		out = append(out, map[string]any{"id": al.ID, "title": al.Title, "count": al.Count, "cover_id": al.CoverID,
			"url": a.albumURL(al.ID), "created_at": al.CreatedAt})
	}
	apiOK(w, map[string]any{"albums": out})
}

func (a *App) apiAlbum(w http.ResponseWriter, r *http.Request) {
	if _, al := a.ownAlbum(w, r); al != nil {
		apiOK(w, a.albumJSON(r, al))
	}
}

// apiCreateAlbum makes an album from your images: {"title", "ids": [...]}.
// "description" is shown on the shared page; "admin_note" only to you and the moderators.
func (a *App) apiCreateAlbum(w http.ResponseWriter, r *http.Request) {
	u := a.apiUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		ContentWarning string   `json:"content_warning"`
		WarningReason  string   `json:"warning_reason"`
		Title          string   `json:"title"`
		Description    string   `json:"description"`
		AdminNote      string   `json:"admin_note"`
		IDs            []string `json:"ids"`
		// Auto marks an album made along the way (the upload form's ticket or mixed upload): it goes
		// away when its last file does. Albums made on purpose stay, empty, until their owner deletes them.
		Auto bool `json:"auto"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, albumMaxBody)).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, a.tr(r, "send JSON like {example}", "example", `{"title": "Trip", "ids": ["…"]}`))
		return
	}
	if len(body.IDs) > albumMaxIDs {
		apiError(w, http.StatusBadRequest, tooManyIDs)
		return
	}
	al := &db.Album{ID: newID(""), Title: trim(strings.TrimSpace(body.Title), 120), UserID: sql.NullInt64{Int64: u.ID, Valid: true}, KeepEmpty: !body.Auto}
	if body.ContentWarning == "" {
		body.ContentWarning = "none"
	}
	if !validWarning(body.ContentWarning) {
		apiError(w, http.StatusBadRequest, a.tr(r, "invalid content warning"))
		return
	}
	al.ContentWarning, al.WarningReason = body.ContentWarning, trim(body.WarningReason, 255)
	if err := a.db.InsertAlbum(r.Context(), al); err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't create the album"))
		return
	}
	al.Description = trim(strings.TrimSpace(body.Description), 1000)
	al.AdminNote = trim(strings.TrimSpace(body.AdminNote), 1000)
	if al.Description != "" || al.AdminNote != "" {
		a.db.UpdateAlbum(r.Context(), al)
	}
	a.addToAlbum(r, u, al, body.IDs)
	apiOK(w, a.albumJSON(r, al))
}

func (a *App) addToAlbum(r *http.Request, u *db.User, al *db.Album, ids []string) int {
	pos, err := a.db.NextPosition(r.Context(), al.ID)
	if err != nil {
		a.log.Error("album position", "album", al.ID, "err", err)
	}
	n := 0
	for _, id := range ids {
		im, err := a.db.Image(r.Context(), id)
		if err != nil || !(im.UserID.Valid && im.UserID.Int64 == u.ID || u.IsAdmin()) {
			continue
		}
		im.AlbumID = sql.NullString{String: al.ID, Valid: true}
		im.Position = pos
		pos++
		if a.db.UpdateImageMeta(r.Context(), im) == nil {
			n++
		}
	}
	return n
}

// apiUpdateAlbum: {"title", "description", "admin_note", "cover_id", "order": [ids], "add": [ids], "remove": [ids]}
func (a *App) apiUpdateAlbum(w http.ResponseWriter, r *http.Request) {
	u, al := a.ownAlbum(w, r)
	if al == nil {
		return
	}
	var body struct {
		ContentWarning *string  `json:"content_warning"`
		WarningReason  *string  `json:"warning_reason"`
		Title          *string  `json:"title"`
		Description    *string  `json:"description"`
		AdminNote      *string  `json:"admin_note"`
		CoverID        *string  `json:"cover_id"`
		Order          []string `json:"order"`
		Add            []string `json:"add"`
		Remove         []string `json:"remove"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, albumMaxBody)).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, a.tr(r, "send JSON"))
		return
	}
	if max(len(body.Order), len(body.Add), len(body.Remove)) > albumMaxIDs {
		apiError(w, http.StatusBadRequest, tooManyIDs)
		return
	}
	if body.Title != nil {
		al.Title = trim(strings.TrimSpace(*body.Title), 120)
	}
	was, why := al.ContentWarning, al.WarningReason
	if body.ContentWarning != nil {
		if !validWarning(*body.ContentWarning) {
			apiError(w, http.StatusBadRequest, a.tr(r, "invalid content warning"))
			return
		}
		al.ContentWarning = *body.ContentWarning
	}
	if body.WarningReason != nil {
		al.WarningReason = trim(*body.WarningReason, 255)
	}
	if al.WarningLocked && !a.changeLockedWarning(w, r, a.db.SetAlbumWarning, al.ID, was, why, al.ContentWarning, al.WarningReason) {
		return
	}
	if body.Description != nil {
		al.Description = trim(strings.TrimSpace(*body.Description), 1000)
	}
	if body.AdminNote != nil {
		al.AdminNote = trim(strings.TrimSpace(*body.AdminNote), 1000)
	}
	if body.CoverID != nil {
		al.CoverID = *body.CoverID
	}
	for _, id := range body.Remove {
		if im, err := a.db.Image(r.Context(), id); err == nil && im.AlbumID.String == al.ID {
			im.AlbumID = sql.NullString{}
			a.db.UpdateImageMeta(r.Context(), im)
			if al.CoverID == id {
				al.CoverID = ""
			}
		}
	}
	a.addToAlbum(r, u, al, body.Add)
	if len(body.Order) > 0 {
		if err := a.db.OrderAlbum(r.Context(), al.ID, body.Order); err != nil {
			a.log.Error("album order", "album", al.ID, "err", err)
			apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save"))
			return
		}
	}
	if err := a.db.UpdateAlbum(r.Context(), al); err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't save"))
		return
	}
	apiOK(w, a.albumJSON(r, al))
}

// apiDeleteAlbum removes the album; its images stay.
func (a *App) apiDeleteAlbum(w http.ResponseWriter, r *http.Request) {
	_, al := a.ownAlbum(w, r)
	if al == nil {
		return
	}
	if err := a.db.DeleteAlbum(r.Context(), al.ID); err != nil {
		apiError(w, http.StatusInternalServerError, a.tr(r, "couldn't delete"))
		return
	}
	apiOK(w, map[string]any{"deleted": al.ID})
}

// ---- pages ----

func (a *App) myAlbums(w http.ResponseWriter, r *http.Request) {
	rows, _ := a.db.Albums(r.Context(), currentUser(r).ID)
	thumbs := map[string]string{}
	for _, al := range rows {
		cover := al.CoverID
		if cover == "" {
			cover = al.FirstID
		}
		if im, err := a.db.Image(r.Context(), cover); err == nil {
			thumbs[al.ID] = strings.TrimPrefix(a.thumbURL(im), a.cfg.LinkURL)
		}
	}
	a.render(w, r, "albums", "My albums", map[string]any{"Albums": rows, "Thumbs": thumbs})
}

func (a *App) editAlbum(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	al, err := a.db.Album(r.Context(), r.PathValue("id"))
	if err != nil || !(al.UserID.Valid && al.UserID.Int64 == u.ID || u.IsAdmin()) {
		a.notFound(w, r)
		return
	}
	in, total, err := a.db.Images(r.Context(), db.ImageQuery{AlbumID: al.ID, Sort: "album", All: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	in, more := showUpTo(r, in, albumPage)
	// The "add files" picker pages through the rest of the owner's files itself (/api/v1/images?not_album=).
	a.render(w, r, "album_edit", "Edit album", map[string]any{"Album": al, "Images": in, "Total": total, "More": more, "Tab": albumEditTab(r.URL.Query().Get("tab"), total)})
}

// albumEditTab is the album editor tab to show: ?tab= when it is one of details, files and add, else
// details, or add for an album with no files yet (there is nothing else to do with it).
func albumEditTab(tab string, files int) string {
	switch tab {
	case "details", "files", "add":
		return tab
	}
	if files == 0 {
		return "add"
	}
	return "details"
}
