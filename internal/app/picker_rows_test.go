package app

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/navi-crwn/pixelhop/web"
)

// On a phone the "Add from my images" grid squeezed its rows to fit its height, so the file names
// under the pictures were cut off. Rows keep their full height and the grid scrolls instead.
func TestFilePickerRowsKeepTheirHeight(t *testing.T) {
	css, _ := fs.ReadFile(web.Static, "static/css/app.css")
	if !strings.Contains(string(css), ".fpick .fpick-grid { grid-auto-rows: max-content;") {
		t.Error("app.css: the file picker grid lets its rows shrink, which hides the file names")
	}
}
