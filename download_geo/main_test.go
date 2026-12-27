package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDownloadFileIfNotExistsRetriesAfterHTTPError(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusServiceUnavailable, http.StatusPartialContent, http.StatusNoContent} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 {
					w.WriteHeader(status)
					if status != http.StatusNoContent {
						_, _ = io.WriteString(w, "unusable response")
					}
					return
				}
				_, _ = io.WriteString(w, "complete file")
			}))
			defer server.Close()

			dir := t.TempDir()
			dst := filepath.Join(dir, "sample.dat")
			err := downloadFileIfNotExists(server.URL, dst)
			if err == nil || !strings.Contains(err.Error(), http.StatusText(status)) {
				t.Errorf("expected HTTP error for %d, got %v", status, err)
			}
			if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("failed response created a cache entry, stat error: %v", err)
			}
			for range 2 {
				if err := downloadFileIfNotExists(server.URL, dst); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(dst)
			if err != nil || string(data) != "complete file" {
				t.Fatalf("unexpected cache contents %q, error: %v", data, err)
			}
			if got := requests.Load(); got != 2 {
				t.Errorf("expected one retry and one cache hit, got %d requests", got)
			}
		})
	}
}

func TestDownloadFileIfNotExistsDiscardsIncompleteFiles(t *testing.T) {
	for _, name := range []string{"empty", "truncated"} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if name == "truncated" {
					w.Header().Set("Content-Length", "100")
					_, _ = io.WriteString(w, "partial data")
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			if err := downloadFileIfNotExists(server.URL, filepath.Join(dir, "sample.dat")); err == nil {
				t.Fatal("expected a download error")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("expected no cached or temporary files, got %v, error: %v", entries, err)
			}
		})
	}
}

func TestDownloadFileIfNotExistsCleansUpAfterRenameError(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "sample.dat")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := os.Mkdir(dst, 0700); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, "complete file")
	}))
	defer server.Close()

	if err := downloadFileIfNotExists(server.URL, dst); err == nil {
		t.Fatal("expected rename to fail")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() || entries[0].Name() != filepath.Base(dst) {
		t.Fatalf("expected only the original directory, got %v, error: %v", entries, err)
	}
}
