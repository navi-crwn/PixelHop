package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/navi-crwn/pixelhop/internal/config"
	"github.com/navi-crwn/pixelhop/internal/db"
	"github.com/navi-crwn/pixelhop/internal/imaging"
	"github.com/navi-crwn/pixelhop/internal/storage"
	"github.com/navi-crwn/pixelhop/internal/video"
)

// Files that were stored by an older version can hold data that is taken out at the upload today: a second picture
// behind the first one, or the location in a video on a server without ffmpeg. "pixelhop clean-media" takes it out of
// them, once, while the server goes on serving.
//
// A cleaned picture gets a new name in storage: the ETag is made of that name, so browsers and CDNs fetch the picture
// again. Its address stays (it is made of the id). The checksum stays too: it is the one of the file as it was uploaded,
// which is how the same upload and a blocked one are recognised.
//
// The server may be handing out, deleting or sharing the same picture at that moment, and it does not know about this
// program. So the old file stays for a minute after the row points at the new one, and then the rows are asked again.

const (
	cleanGrace   = time.Minute
	cleanPending = 512 << 20        // bytes of old files that may wait for their minute
	cleanDone    = "clean_media_at" // setting: the last picture that is finished with, so that a new start goes on there
)

type CleanReport struct {
	Looked, Cleaned int
	Read, Saved     int64
	Kinds           map[string]int // what was found: gps, camera, extra ...
	Failed          []string       // ids of files that could not be read
}

func cleanKey(key string) string {
	ext := path.Ext(key)
	return strings.TrimSuffix(key, ext) + "_c" + ext
}

type cleaner struct {
	db       *db.DB
	tmp      string // for videos
	backends map[string]storage.Backend
	grace    time.Duration
	report   CleanReport
	waiting  []oldFile
	bytes    int64
}

type oldFile struct {
	db.OldFile
	due time.Time
}

// CleanMedia goes through the stored pictures and videos, the oldest first, from where the last run stopped. A dry run only reads.
// It stops between two pictures when ctx ends; nothing is lost then.
func CleanMedia(ctx context.Context, cfg *config.Config, d *db.DB, dry bool, progress func(CleanReport)) (CleanReport, error) {
	backends, _, err := openBackends(cfg)
	if err != nil {
		return CleanReport{}, err
	}
	tmp := filepath.Join(cfg.DataDir, "tmp") // the server clears it
	if _, err := os.Stat(tmp); err != nil {
		tmp = ""
	}
	c := &cleaner{db: d, tmp: tmp, backends: backends, grace: cleanGrace, report: CleanReport{Kinds: map[string]int{}}}
	err = c.run(ctx, dry, progress)
	if ctx.Err() != nil {
		err = ctx.Err() // whatever was going on at that moment
	}
	return c.report, err
}

func (c *cleaner) run(ctx context.Context, dry bool, progress func(CleanReport)) error {
	if !dry { // left by a run that was stopped
		old, err := c.db.OldFiles(ctx)
		if err != nil {
			return err
		}
		for _, f := range old {
			c.wait(f)
		}
	}
	pos := db.ParseCleanPos(c.db.Setting(ctx, cleanDone, ""))
	seen := map[string]bool{} // files that several uploads share
	for {
		ims, err := c.db.MediaAfter(ctx, pos, 200)
		if err != nil {
			return err
		}
		if len(ims) == 0 {
			break
		}
		for _, im := range ims {
			pos = db.CleanPos{CreatedAt: im.CreatedAt, ID: im.ID}
			if c.backends[im.Backend] == nil || seen[im.KeyFull] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := c.one(ctx, im, dry); err != nil {
				return fmt.Errorf("%s: %w", im.ID, err)
			}
			if len(seen) > 100_000 {
				clear(seen) // looking at one twice does no harm
			}
			seen[im.KeyFull], seen[cleanKey(im.KeyFull)] = true, true
			if dry {
				continue
			}
			if err := c.db.SetSetting(context.WithoutCancel(ctx), cleanDone, pos.String()); err != nil {
				return err
			}
			if err := c.remove(ctx, false); err != nil {
				return err
			}
		}
		progress(c.report)
	}
	return c.remove(ctx, true)
}

func (c *cleaner) wait(f db.OldFile) {
	c.waiting = append(c.waiting, oldFile{f, time.Now().Add(c.grace)})
	c.bytes += f.Was
}

func (c *cleaner) one(ctx context.Context, im *db.Image, dry bool) error {
	b := c.backends[im.Backend]
	c.report.Looked++
	obj, err := b.Get(ctx, im.KeyFull, "")
	if errors.Is(err, storage.ErrNotFound) {
		c.report.Failed = append(c.report.Failed, im.ID)
		return nil
	}
	if err != nil {
		return err
	}
	if im.Kind() == "video" {
		return c.video(ctx, im, obj.Body, dry)
	}
	data, err := io.ReadAll(io.LimitReader(obj.Body, 200<<20))
	obj.Body.Close()
	if err != nil {
		return err
	}
	c.report.Read += int64(len(data))
	out, err := imaging.Clean(data)
	if err != nil {
		c.report.Failed = append(c.report.Failed, im.ID)
		return nil
	}
	if bytes.Equal(out, data) {
		return nil
	}
	return c.replace(ctx, im, bytes.NewReader(out), int64(len(out)), int64(len(data)), imaging.MetadataFound(data), dry)
}

// video does the same for a video: on disk, and without ffmpeg also when there is one. What ffmpeg has cleaned stays.
func (c *cleaner) video(ctx context.Context, im *db.Image, body io.ReadCloser, dry bool) error {
	defer body.Close()
	f, err := os.CreateTemp(c.tmp, "media-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	was, err := io.Copy(f, body)
	if err != nil {
		return err
	}
	c.report.Read += was
	info, err := video.Clean(f, was)
	if errors.Is(err, video.ErrFormat) {
		c.report.Failed = append(c.report.Failed, im.ID)
		return nil
	}
	if err != nil || !info.Changed {
		return err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return c.replace(ctx, im, f, size, was, info.Found, dry)
}

// replace stores the clean file and points the rows at it.
func (c *cleaner) replace(ctx context.Context, im *db.Image, out io.Reader, size, was int64, found []string, dry bool) error {
	c.report.Cleaned++
	c.report.Saved += was - size
	for _, k := range found {
		c.report.Kinds[k]++
	}
	if dry {
		return nil
	}
	// From here to the row it is one step, also when the program is being stopped.
	ctx = context.WithoutCancel(ctx)
	b := c.backends[im.Backend]
	f := db.OldFile{Backend: im.Backend, Old: im.KeyFull, New: cleanKey(im.KeyFull), Size: size, Was: was, Stripped: imaging.JoinKinds(im.Stripped, found)}
	if err := b.Put(ctx, f.New, out, f.Size, im.Mime); err != nil {
		return err
	}
	if _, err := c.db.ReplaceCleaned(ctx, f); err != nil {
		return errors.Join(err, b.Delete(ctx, f.New))
	}
	c.wait(f)
	return nil
}

// remove deletes the old files whose minute is over; with all it waits for the rest.
func (c *cleaner) remove(ctx context.Context, all bool) error {
	for len(c.waiting) > 0 {
		f, b := c.waiting[0], c.backends[c.waiting[0].Backend]
		if left := time.Until(f.due); left > 0 {
			if !all && c.bytes < cleanPending {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(left):
			}
		}
		// An upload of the same file may have been given the old name in the meantime.
		more, err := c.db.ReplaceCleaned(ctx, f.OldFile)
		if err != nil {
			return err
		}
		if more > 0 {
			c.waiting[0].due = time.Now().Add(c.grace)
			continue
		}
		if err := b.Delete(ctx, f.Old); err != nil {
			return fmt.Errorf("delete %s: %w", f.Old, err)
		}
		// Or the picture was deleted while it was cleaned: then the new file must go as well.
		if n, err := c.db.CountKeyRefs(ctx, f.New); err != nil {
			return err
		} else if n == 0 {
			if err := b.Delete(ctx, f.New); err != nil {
				return fmt.Errorf("delete %s: %w", f.New, err)
			}
		}
		if err := c.db.ForgetOldFile(ctx, f.OldFile); err != nil {
			return err
		}
		c.bytes -= f.Was
		c.waiting = c.waiting[1:]
	}
	return nil
}
