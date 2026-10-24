package updater

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoverReleaseFallsBackToReleasePage(t *testing.T) {
	const manifest = `{"payload":{"version":"1.2.3"},"signature":"test"}`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/latest":
			http.Error(w, "rate limited", http.StatusForbidden)
		case "/releases/latest":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"release":{"tag":{"name":"v1.2.3"},"release":{"attach_files":[{"name":"update-manifest.json","cli_download_url":%q},{"name":"LanProjectSync.exe","cli_download_url":%q}]}}}`,
				"https://"+r.Host+"/update-manifest.json",
				"https://"+r.Host+"/LanProjectSync.exe",
			)
		case "/update-manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, manifest)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	oldAPI, oldPage := giteeReleaseAPI, giteeReleasePage
	giteeReleaseAPI = server.URL + "/api/latest"
	giteeReleasePage = server.URL + "/releases/latest"
	defer func() {
		giteeReleaseAPI, giteeReleasePage = oldAPI, oldPage
	}()

	envelope, assetURL, err := discoverRelease(context.Background(), server.Client(), "update-manifest.json", "LanProjectSync.exe")
	if err != nil {
		t.Fatal(err)
	}
	if string(envelope) != manifest {
		t.Fatalf("manifest = %s", envelope)
	}
	if assetURL != server.URL+"/LanProjectSync.exe" {
		t.Fatalf("asset URL = %q", assetURL)
	}
}
