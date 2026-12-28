package app

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// uploadBy sends a file in the way named by how, with form options, and gives back the answer's file.
func uploadBy(t *testing.T, h http.Handler, how, key string, data []byte, opts map[string]string) (id string, dup bool, expires int64) {
	t.Helper()
	auth := func(req *http.Request) *httptest.ResponseRecorder {
		req.Header.Set("Authorization", "Bearer "+key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range opts {
		mw.WriteField(k, v)
	}
	path := "/api/v1/upload"
	if how == "chunks" {
		start := httptest.NewRequest("POST", "/api/v1/uploads", bytes.NewReader([]byte(`{"name":"same","size":`+strconv.Itoa(len(data))+`}`)))
		var s struct{ Data struct{ ID string } }
		json.Unmarshal(auth(start).Body.Bytes(), &s)
		if rec := auth(httptest.NewRequest("PUT", "/api/v1/uploads/"+s.Data.ID+"?offset=0", bytes.NewReader(data))); rec.Code != 200 {
			t.Fatalf("piece: %d %s", rec.Code, rec.Body)
		}
		path = "/api/v1/uploads/" + s.Data.ID + "/finish"
	} else {
		fw, _ := mw.CreateFormFile("file", "same")
		fw.Write(data)
	}
	mw.Close()
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := auth(req)
	var out struct {
		Data struct {
			ID        string
			Duplicate bool
			ExpiresAt int64 `json:"expires_at"`
		}
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code >= 300 || out.Data.ID == "" {
		t.Fatalf("%s: %d %s", how, rec.Code, rec.Body)
	}
	return out.Data.ID, out.Data.Duplicate, out.Data.ExpiresAt
}

// The same file with the same choices gives the old link; with other choices the old link would not do what
// was asked for.
func TestSameFileWithOtherChoicesGetsItsOwnLink(t *testing.T) {
	for name, tc := range map[string]struct {
		how  string
		data []byte
	}{"picture": {"form", testPNG(40, 30)}, "pdf": {"form", []byte(testPDF)}, "big file": {"chunks", []byte(testPDF)}} {
		t.Run(name, func(t *testing.T) {
			a, h := ssoApp(t)
			ctx := t.Context()
			a.cfg.UploadsPerMinute = 1000
			u := linked(t, a, "7", "c@example.com")
			key := memberKey(t, a, u.ID)
			up := func(opts map[string]string) (string, bool, int64) {
				return uploadBy(t, h, tc.how, key, tc.data, opts)
			}

			first, dup, _ := up(nil)
			if dup {
				t.Fatal("the first upload is a duplicate")
			}
			if again, dup, _ := up(nil); again != first || !dup {
				t.Errorf("the same again: %s duplicate=%v, want %s", again, dup, first)
			}
			id, dup, exp := up(map[string]string{"expire": "1h"})
			if id == first || dup || exp < time.Now().Unix() || exp > time.Now().Add(2*time.Hour).Unix() {
				t.Errorf("with an expiry: %s duplicate=%v expires=%d", id, dup, exp)
			}
			if again, dup, _ := up(nil); again != first || !dup {
				t.Errorf("without one afterwards: %s duplicate=%v, want the one that stays, %s", again, dup, first)
			}
			if id, dup, _ := up(map[string]string{"content_warning": "adult"}); id == first || dup {
				t.Errorf("marked adult: %s duplicate=%v", id, dup)
			}
			album := &struct{ id string }{}
			if err := a.db.QueryRowContext(ctx, `INSERT INTO albums (id,user_id,title,owner_token,created_at) VALUES ('album12345',?,'x','',1) RETURNING id`, u.ID).Scan(&album.id); err != nil {
				t.Fatal(err)
			}
			in, dup, _ := up(map[string]string{"album_id": album.id})
			if in == first || dup {
				t.Errorf("into an album: %s duplicate=%v", in, dup)
			}
			if again, dup, _ := up(map[string]string{"album_id": album.id}); again != in || !dup {
				t.Errorf("into the album again: %s duplicate=%v, want %s", again, dup, in)
			}
			// The owner closed the old one since: a new public upload is not that link.
			for _, set := range []string{"private=1", "private=0, pass_hash='x'"} {
				a.db.ExecContext(ctx, `UPDATE images SET `+set+` WHERE id=?`, first)
				id, dup, _ := up(nil)
				if id == first || dup {
					t.Errorf("after %s: %s duplicate=%v", set, id, dup)
				}
				a.db.ExecContext(ctx, `DELETE FROM images WHERE id=?`, id)
			}
		})
	}
}
