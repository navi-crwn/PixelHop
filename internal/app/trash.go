package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// trashDays is how long a deleted file can still be restored.
const trashDays = 7

type trashItem struct {
	*db.Image
	Left int64 // when it will be removed for good
}

func (a *App) trashPage(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	ims, total, err := a.db.Images(r.Context(), db.ImageQuery{UserID: u.ID, Trash: true, All: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	ims, more := showUpTo(r, ims, trashPageN)
	var items []trashItem
	for _, im := range ims {
		items = append(items, trashItem{Image: im, Left: a.db.DeletedAt(r.Context(), im.ID) + trashDays*86400})
	}
	a.render(w, r, "trash", "Trash", map[string]any{"Items": items, "Total": total, "More": more, "Days": trashDays})
}

func (a *App) ownTrashed(w http.ResponseWriter, r *http.Request) *db.Image {
	u := currentUser(r)
	im, err := a.db.Image(r.Context(), r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		// Already deleted for good (a double click or a second tab).
		http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
		return nil
	}
	if err != nil {
		a.serverError(w, r, err)
		return nil
	}
	if im.UserID.Int64 != u.ID {
		a.notFound(w, r)
		return nil
	}
	if !a.db.Trashed(r.Context(), im.ID) {
		// Already restored (a double click or a second tab): nothing left to do here.
		http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
		return nil
	}
	return im
}

func (a *App) trashRestore(w http.ResponseWriter, r *http.Request) {
	if im := a.ownTrashed(w, r); im != nil {
		if err := a.restoreImage(r.Context(), im.ID); err != nil {
			a.serverError(w, r, err)
			return
		}
		http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
	}
}

// restoreImage takes a file out of the trash. It waits for a removal that is under way: that one looks at the
// row again under the same lock, so a file is either back with its bytes or gone, never back without them.
func (a *App) restoreImage(ctx context.Context, id string) error {
	a.shareMu.Lock()
	defer a.shareMu.Unlock()
	return a.db.RestoreImage(ctx, id)
}

// removeTrashed deletes a file for good if it is still in the trash and went there at or before the given
// time. False means it was left alone (or was gone already).
func (a *App) removeTrashed(ctx context.Context, im *db.Image, before int64) (bool, error) {
	owner := im.UserID
	return a.removeImageIf(ctx, im, func(now *db.Image) bool {
		at := a.db.DeletedAt(context.WithoutCancel(ctx), now.ID)
		return at > 0 && at <= before && now.UserID == owner
	})
}

// trashRestoreAll brings every file in the trash back at once.
func (a *App) trashRestoreAll(w http.ResponseWriter, r *http.Request) {
	a.shareMu.Lock() // see restoreImage
	_, err := a.db.RestoreTrash(r.Context(), currentUser(r).ID)
	a.shareMu.Unlock()
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
}

func (a *App) trashDelete(w http.ResponseWriter, r *http.Request) {
	if im := a.ownTrashed(w, r); im != nil {
		if _, err := a.removeTrashed(r.Context(), im, time.Now().Unix()); err != nil {
			a.serverError(w, r, err)
			return
		}
		a.db.DeleteEmptyAlbums(r.Context())
		http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
	}
}

func (a *App) trashEmpty(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	started := time.Now().Unix()
	ims, _, err := a.db.Images(r.Context(), db.ImageQuery{UserID: u.ID, Trash: true, All: true})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	for _, im := range ims {
		if _, err := a.removeTrashed(r.Context(), im, started); err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	a.db.DeleteEmptyAlbums(r.Context())
	http.Redirect(w, r, "/dashboard/trash", http.StatusSeeOther)
}

// purgeTrash removes files that have waited in the trash for a week.
func (a *App) purgeTrash(ctx context.Context) {
	before := time.Now().Unix() - trashDays*86400
	if a.removeBatches(ctx, "janitor: trash", func() ([]*db.Image, error) {
		return a.db.PurgeableTrash(ctx, before, 100)
	}, func(im *db.Image) (bool, error) {
		return a.removeTrashed(ctx, im, before)
	}) > 0 {
		a.db.DeleteEmptyAlbums(ctx)
	}
}
