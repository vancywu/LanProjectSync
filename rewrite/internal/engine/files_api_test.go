package engine

import (
	"context"
	"strings"
	"testing"
)

func TestFileListIsRootConfined(t *testing.T) {
	_, remote, _, _, client := fixture(t)
	put(t, remote, "visible.txt", "hello")
	put(t, remote, "sub/nested.txt", "nested")
	var listing FileListing
	if err := client.Call(context.Background(), "GET", "/fs/list?project=project&path=", nil, &listing, ""); err != nil {
		t.Fatal(err)
	}
	if listing.ReadOnly != true || len(listing.Entries) != 2 {
		t.Fatalf("unexpected root listing: %+v", listing)
	}
	for _, entry := range listing.Entries {
		if entry.Path == "sub" && !entry.Dir {
			t.Fatalf("subdirectory not marked as dir: %+v", entry)
		}
	}
	if err := client.Call(context.Background(), "GET", "/fs/list?project=project&path=../", nil, &listing, ""); err == nil || !strings.Contains(err.Error(), "非法") {
		t.Fatalf("path traversal was not rejected: %v", err)
	}
}
