package downloader

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDownloadFilesDetailedPreservesExistingOnFailure(t *testing.T) {
	tmpDir := t.TempDir()

	// Seed existing files
	existingGoodPath := filepath.Join(tmpDir, "good.txt")
	if err := os.WriteFile(existingGoodPath, []byte("old-good"), 0644); err != nil {
		t.Fatal(err)
	}
	existingFailPath := filepath.Join(tmpDir, "fail.txt")
	if err := os.WriteFile(existingFailPath, []byte("old-important-data"), 0644); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("new-updated-data"))
		case "/empty":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	d := New()
	d.SetRetryPolicy(1, 10*time.Millisecond)

	files := []FileInfo{
		{Name: "good.txt", URL: srv.URL + "/good"},
		{Name: "fail.txt", URL: srv.URL + "/fail"},
		{Name: "missing_empty.txt", URL: srv.URL + "/empty"},
	}

	results := d.DownloadFilesDetailed(files, tmpDir)
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	// good.txt should be updated
	if !results[0].Success {
		t.Fatalf("expected good.txt success, got err: %v", results[0].Error)
	}
	gotGood, _ := os.ReadFile(existingGoodPath)
	if string(gotGood) != "new-updated-data" {
		t.Fatalf("good.txt content = %q, want new-updated-data", string(gotGood))
	}

	// fail.txt should fail and preserve old content
	if results[1].Success || !results[1].KeptExisting {
		t.Fatalf("expected fail.txt failure with KeptExisting=true, got %+v", results[1])
	}
	gotFail, _ := os.ReadFile(existingFailPath)
	if string(gotFail) != "old-important-data" {
		t.Fatalf("fail.txt was overwritten! got %q, want old-important-data", string(gotFail))
	}

	// missing_empty.txt should fail (empty response) and KeptExisting=false
	if results[2].Success || results[2].KeptExisting {
		t.Fatalf("expected missing_empty.txt failure with KeptExisting=false, got %+v", results[2])
	}
	if FileExists(filepath.Join(tmpDir, "missing_empty.txt")) {
		t.Fatal("empty downloaded file should not exist on disk")
	}
}
