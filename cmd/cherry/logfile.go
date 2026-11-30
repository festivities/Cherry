package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// hourlyLog is the log file of log.dir (owner, 2026-11-30): every line, as the journal had them, in
// cherry-YYYYMMDD-HH.log (local time, like the lines' own stamps), a new file each hour. When an hour ends its file is
// gzipped (cherry-YYYYMMDD-HH.log.gz) and files older than keep, then the oldest beyond max bytes in all, are deleted, in
// the background. It replaces the journal for Cherry's own lines: journald stored each ~300-byte line with ~300 bytes of
// metadata, uncompressed, in a 4 GB journal shared with the host's other services (5 hours of history at peak), and
// dropped lines past 10k per 30 s. A write the file refuses (disk full, directory gone) goes to stdout instead.
type hourlyLog struct {
	dir  string
	keep time.Duration // 0 = no age limit
	max  int64         // 0 = no size limit
	now  func() time.Time

	mu   sync.Mutex
	hour string   // the hour key of f ("20060102-15")
	f    *os.File // nil when the hour's file could not be opened

	tidyMu sync.Mutex // one tidy at a time
	tidied chan struct{}
}

const logHourKey = "20060102-15"

func newHourlyLog(dir string, keepDays int, maxBytes int64) (*hourlyLog, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	return &hourlyLog{dir: dir, keep: time.Duration(keepDays) * 24 * time.Hour, max: maxBytes, now: time.Now}, nil
}

func (h *hourlyLog) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if key := h.now().Format(logHourKey); key != h.hour {
		h.openLocked(key)
	}
	if h.f != nil {
		if n, err := h.f.Write(p); err == nil {
			return n, nil
		}
	}
	return os.Stdout.Write(p)
}

// openLocked closes the previous hour's file, opens (appends to) the hour key's and starts a tidy. An open that fails is
// retried at the next hour; meanwhile lines go to stdout. The caller holds mu.
func (h *hourlyLog) openLocked(key string) {
	if h.f != nil {
		_ = h.f.Close()
		h.f = nil
	}
	h.hour = key
	f, err := os.OpenFile(filepath.Join(h.dir, "cherry-"+key+".log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o640)
	if err != nil {
		fmt.Fprintf(os.Stdout, "cherry: log file: %v (logging to stdout until the next hour)\n", err)
		return
	}
	h.f = f
	go h.tidy(key)
}

// tidy gzips every finished hour's file, then deletes what is past the age or size limit. current is never touched.
func (h *hourlyLog) tidy(current string) {
	h.tidyMu.Lock()
	defer h.tidyMu.Unlock()
	if h.tidied != nil {
		defer func() { h.tidied <- struct{}{} }()
	}
	stale, _ := filepath.Glob(filepath.Join(h.dir, "cherry-*.gz.tmp")) // left by a compression a crash cut off
	for _, name := range stale {
		_ = os.Remove(name)
	}
	plain, _ := filepath.Glob(filepath.Join(h.dir, "cherry-*.log"))
	for _, name := range plain {
		if filepath.Base(name) != "cherry-"+current+".log" {
			if err := gzipLog(name); err != nil {
				fmt.Fprintf(os.Stdout, "cherry: log compress %s: %v\n", filepath.Base(name), err)
			}
		}
	}
	h.prune(current)
}

// prune deletes the files whose hour is older than keep, then the oldest until the total is within max.
func (h *hourlyLog) prune(current string) {
	names, _ := filepath.Glob(filepath.Join(h.dir, "cherry-*.log*"))
	sort.Strings(names) // cherry-YYYYMMDD-HH sorts by time
	type file struct {
		name string
		size int64
	}
	var files []file
	var total int64
	for _, name := range names {
		base := filepath.Base(name)
		if strings.HasSuffix(base, ".tmp") {
			continue
		}
		info, err := os.Stat(name)
		if err != nil {
			continue
		}
		key := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(base, "cherry-"), ".gz"), ".log")
		if key != current && h.keep > 0 {
			if t, err := time.ParseInLocation(logHourKey, key, time.Local); err == nil && h.now().Sub(t) > h.keep+time.Hour {
				_ = os.Remove(name)
				continue
			}
		}
		files = append(files, file{name, info.Size()})
		total += info.Size()
	}
	for i := 0; h.max > 0 && total > h.max && i < len(files); i++ {
		if strings.HasPrefix(filepath.Base(files[i].name), "cherry-"+current+".log") {
			break // never the file being written
		}
		if os.Remove(files[i].name) == nil {
			total -= files[i].size
		}
	}
}

// gzipLog compresses name to name.gz (through a .tmp file, so a crash never leaves a half file under the final name) and
// removes name. BestSpeed: a peak hour is ~1 GB, and level 1 takes about half the CPU of the default for ~30 % more bytes.
func gzipLog(name string) error {
	src, err := os.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := name + ".gz.tmp"
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	zw, _ := gzip.NewWriterLevel(dst, gzip.BestSpeed)
	_, err = io.Copy(zw, src)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, name+".gz")
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = src.Close()
	return os.Remove(name)
}
