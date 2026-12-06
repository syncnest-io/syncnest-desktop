package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/syncnest-io/syncnest-desktop/internal/drive"
)

func TestPreviewAssetHandlerServesVideoRanges(t *testing.T) {
	videoPath := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(videoPath, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	const token = "0123456789abcdef0123456789abcdef"
	handler := previewAssetHandler(http.NotFoundHandler(), func(candidate string, response http.ResponseWriter, request *http.Request) bool {
		if candidate != token {
			return false
		}
		response.Header().Set("Cache-Control", "private, max-age=300")
		http.ServeFile(response, request, videoPath)
		return true
	})
	request := httptest.NewRequest(http.MethodGet, drive.VideoPreviewPathPrefix+token, nil)
	request.Header.Set("Range", "bytes=2-5")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusPartialContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusPartialContent)
	}
	if body := response.Body.String(); body != "2345" {
		t.Fatalf("body = %q, want %q", body, "2345")
	}
	if response.Header().Get("Cache-Control") != "private, max-age=300" {
		t.Fatalf("cache control = %q", response.Header().Get("Cache-Control"))
	}
}

func TestPreviewAssetHandlerForwardsOtherAssets(t *testing.T) {
	assetFiles := http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusNoContent)
	})
	handler := previewAssetHandler(assetFiles, func(string, http.ResponseWriter, *http.Request) bool {
		t.Fatal("resolver called for a regular asset")
		return false
	})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}
