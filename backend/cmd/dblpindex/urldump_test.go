package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// dumpServer serves dump at /dblp.xml.gz like dblp does: ETag, Range and
// If-Range (http.ServeContent), and its MD5 at /dblp.xml.gz.md5 unless md5 is
// "-". cut, when positive, ends the first full GET after that many bytes.
type dumpServer struct {
	dump   []byte
	etag   string
	md5    string
	cut    int
	gets   atomic.Int32
	ranges []string
}

func (s *dumpServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/dblp.xml.gz.md5":
		if s.md5 == "-" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, s.md5+"  dblp.xml.gz\n")
	case "/dblp.xml.gz":
		w.Header().Set("ETag", s.etag)
		if r.Method == http.MethodGet {
			n := s.gets.Add(1)
			s.ranges = append(s.ranges, r.Header.Get("Range"))
			if n == 1 && s.cut > 0 {
				w.Header().Set("Content-Length", strconv.Itoa(len(s.dump)))
				w.WriteHeader(http.StatusOK)
				w.Write(s.dump[:s.cut])
				// Drop the connection mid-body.
				panic(http.ErrAbortHandler)
			}
		}
		http.ServeContent(w, r, "dblp.xml.gz", time.Date(2026, 12, 10, 0, 46, 16, 0, time.UTC), bytes.NewReader(s.dump))
	default:
		http.NotFound(w, r)
	}
}

func newDump(t *testing.T, size int) ([]byte, string) {
	t.Helper()
	b := make([]byte, size)
	rand.New(rand.NewSource(1)).Read(b)
	sum := md5.Sum(b)
	return b, hex.EncodeToString(sum[:])
}

func fastRetries(t *testing.T) {
	t.Helper()
	prev := urlRetryWait
	urlRetryWait = time.Millisecond
	t.Cleanup(func() { urlRetryWait = prev })
}

// readAll opens the dump as build does, reads it, closes it, then verifies.
func readAll(t *testing.T, url string) (dumpInfo, []byte, error) {
	t.Helper()
	ctx := context.Background()
	info, open, err := urlDump(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	body, err := open(ctx)
	if err != nil {
		return info, nil, err
	}
	got, err := io.ReadAll(body)
	body.Close()
	if err != nil {
		return info, got, err
	}
	return info, got, info.verify()
}

func TestURLDumpWhole(t *testing.T) {
	dump, sum := newDump(t, 300_000)
	s := &dumpServer{dump: dump, etag: `"abc-1"`, md5: sum}
	srv := httptest.NewServer(s)
	defer srv.Close()

	info, got, err := readAll(t, srv.URL+"/dblp.xml.gz")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, dump) {
		t.Fatal("dump differs")
	}
	if info.etag != `"abc-1"` || info.size != int64(len(dump)) || info.modified.Day() != 10 {
		t.Errorf("info %+v", info)
	}
}

func TestURLDumpResumesAfterDrop(t *testing.T) {
	fastRetries(t)
	dump, sum := newDump(t, 300_000)
	s := &dumpServer{dump: dump, etag: `"abc-1"`, md5: sum, cut: 100_000}
	srv := httptest.NewServer(s)
	defer srv.Close()

	_, got, err := readAll(t, srv.URL+"/dblp.xml.gz")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, dump) {
		t.Fatal("resumed dump differs")
	}
	if len(s.ranges) != 2 || !strings.HasPrefix(s.ranges[1], "bytes=") || s.ranges[1] == "bytes=0-" {
		t.Errorf("requests %q, want a full GET then a Range for the rest", s.ranges)
	}
}

func TestURLDumpChecksumMismatch(t *testing.T) {
	dump, _ := newDump(t, 50_000)
	s := &dumpServer{dump: dump, etag: `"abc-1"`, md5: strings.Repeat("0", 32)}
	srv := httptest.NewServer(s)
	defer srv.Close()

	if _, _, err := readAll(t, srv.URL+"/dblp.xml.gz"); err == nil || !strings.Contains(err.Error(), "MD5") {
		t.Fatalf("err %v, want an MD5 mismatch", err)
	}
}

func TestURLDumpWithoutChecksum(t *testing.T) {
	dump, _ := newDump(t, 50_000)
	s := &dumpServer{dump: dump, etag: `"abc-1"`, md5: "-"}
	srv := httptest.NewServer(s)
	defer srv.Close()

	if _, _, err := readAll(t, srv.URL+"/dblp.xml.gz"); err != nil {
		t.Fatal(err)
	}
}

func TestURLDumpChangedMidDownload(t *testing.T) {
	fastRetries(t)
	dump, sum := newDump(t, 300_000)
	s := &dumpServer{dump: dump, etag: `"abc-1"`, md5: sum, cut: 100_000}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.gets.Load() >= 1 {
			s.etag = `"abc-2"` // a new dump is published after the first GET
		}
		s.ServeHTTP(w, r)
	}))
	defer srv.Close()

	if _, _, err := readAll(t, srv.URL+"/dblp.xml.gz"); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("err %v, want the dump to have changed", err)
	}
}

func TestURLDumpVerifyDrainsShortTailOnly(t *testing.T) {
	dump, sum := newDump(t, 300_000)
	s := &dumpServer{dump: dump, etag: `"abc-1"`, md5: sum}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ctx := context.Background()

	for _, tc := range []struct {
		read int
		ok   bool
	}{
		{len(dump) - 8, true}, // the gzip trailer, say
		{1000, false},         // the build stopped far from the end
	} {
		prev := urlDrainLimit
		urlDrainLimit = 1024
		info, open, err := urlDump(ctx, srv.URL+"/dblp.xml.gz")
		if err != nil {
			t.Fatal(err)
		}
		body, _ := open(ctx)
		io.CopyN(io.Discard, body, int64(tc.read))
		body.Close()
		err = info.verify()
		urlDrainLimit = prev
		if (err == nil) != tc.ok {
			t.Errorf("read %d of %d: verify err %v, want ok=%v", tc.read, len(dump), err, tc.ok)
		}
	}
}

func TestURLDumpGivesUp(t *testing.T) {
	fastRetries(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("ETag", `"x"`)
			w.Header().Set("Content-Length", "10")
			return
		}
		if r.URL.Path == "/dblp.xml.gz.md5" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	if _, _, err := readAll(t, srv.URL+"/dblp.xml.gz"); err == nil || !strings.Contains(err.Error(), "in a row") {
		t.Fatalf("err %v, want it to give up", err)
	}
}
