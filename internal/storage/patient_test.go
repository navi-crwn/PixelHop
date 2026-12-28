package storage

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A file that takes long to pass on is not cut off; a storage server that says nothing is.
func TestPatientClient(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/silent" {
			<-release
			return
		}
		for range 8 {
			io.WriteString(w, "12345678")
			w.(http.Flusher).Flush()
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer srv.Close()
	defer close(release)
	c := patientClient(150 * time.Millisecond)
	resp, err := c.Get(srv.URL + "/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, err := io.ReadAll(resp.Body); err != nil || len(b) != 64 {
		t.Fatalf("%d bytes, %v", len(b), err)
	}
	if resp, err := c.Get(srv.URL + "/silent"); err == nil {
		resp.Body.Close()
		t.Error("waited for a server that does not answer")
	}
	if got := putLimit(100 << 20); got < 8*time.Minute || putLimit(0) != 2*time.Minute {
		t.Errorf("100 MB may take %v", got)
	}
}
