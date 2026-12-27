package db

import (
	"reflect"
	"testing"
)

// A tag cut to 24 characters must not end in a dash; the long name and the short one are the same tag.
func TestCleanTagsCutLeavesNoDash(t *testing.T) {
	got := CleanTags([]string{"aaaaaaaaaaaaaaaaaaaaaaa b", "aaaaaaaaaaaaaaaaaaaaaaa"})
	if want := []string{"aaaaaaaaaaaaaaaaaaaaaaa"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("CleanTags = %q, want %q", got, want)
	}
}
