package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHourlyLog: a new file each hour; the finished hour is gzipped with its lines; expired files and a crash's temp file
// are removed; the size limit deletes the oldest files but never the one being written.
func TestHourlyLog(t *testing.T) {
	dir := t.TempDir()
	h, err := newHourlyLog(dir, 14, 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 19, 59, 0, 0, time.Local)
	h.now = func() time.Time { return now }
	h.tidied = make(chan struct{}, 4)
	t.Cleanup(func() { _ = h.f.Close() })
	expired := "cherry-" + now.Add(-20*24*time.Hour).Format(logHourKey) + ".log.gz"
	for _, name := range []string{expired, "cherry-20261130-10.log.gz.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}

	fmt.Fprintln(h, "line one")
	<-h.tidied
	now = now.Add(2 * time.Minute) // 20:01, the next hour
	fmt.Fprintln(h, "line two")
	<-h.tidied

	if got := readGz(t, filepath.Join(dir, "cherry-20261130-19.log.gz")); got != "line one\n" {
		t.Fatalf("hour 19 gz = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "cherry-20261130-20.log")); string(got) != "line two\n" {
		t.Fatalf("hour 20 = %q", got)
	}
	for _, gone := range []string{"cherry-20261130-19.log", expired, "cherry-20261130-10.log.gz.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists (%v)", gone, err)
		}
	}

	// Size limit: three 100-byte hours and the current file over 250 bytes in all lose the oldest hour only.
	for _, hr := range []string{"15", "16", "17"} {
		if err := os.WriteFile(filepath.Join(dir, "cherry-20261130-"+hr+".log.gz"), make([]byte, 100), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Remove(filepath.Join(dir, "cherry-20261130-19.log.gz"))
	h.max = 250
	h.prune("20261130-20")
	for hr, want := range map[string]bool{"15": false, "16": true, "17": true} {
		if _, err := os.Stat(filepath.Join(dir, "cherry-20261130-"+hr+".log.gz")); (err == nil) != want {
			t.Fatalf("hour %s kept = %v, want %v", hr, err == nil, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "cherry-20261130-20.log")); err != nil {
		t.Fatalf("the current file was removed: %v", err)
	}
}

func readGz(t *testing.T, name string) string {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
