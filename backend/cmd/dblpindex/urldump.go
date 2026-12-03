package main

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// The dump is about a gigabyte, read over as long as the build takes. These
// bound how a slow or broken download is handled.
var (
	// urlStallTimeout abandons a connection that delivers nothing for this
	// long; the download then resumes on a new one.
	urlStallTimeout = 2 * time.Minute
	// urlMaxRetries is how many times in a row a download may fail without
	// delivering a byte before the build gives up.
	urlMaxRetries = 5
	// urlRetryWait is the wait before the first retry; it doubles each time.
	urlRetryWait = 2 * time.Second
	// urlDrainLimit is the most of the dump left unread after the build that
	// the check still reads to the end (the gzip trailer, typically).
	urlDrainLimit int64 = 1 << 20
)

var urlClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 30 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
}}

// urlDump describes the dump at url (DBLP_DUMP_URL) from its response headers,
// so an unchanged dump is recognised by its ETag without downloading it. The
// returned open streams it, resuming after a dropped connection, and
// dumpInfo.verify then checks the whole dump arrived, and against dblp's
// published MD5 (url + ".md5") when there is one.
func urlDump(ctx context.Context, url string) (dumpInfo, func(context.Context) (io.ReadCloser, error), error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return dumpInfo{}, nil, fmt.Errorf("DBLP_DUMP_URL=%q: %w", url, err)
	}
	resp, err := urlClient.Do(req)
	if err != nil {
		return dumpInfo{}, nil, fmt.Errorf("look up dump %s: %w", url, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return dumpInfo{}, nil, fmt.Errorf("look up dump %s: %s", url, resp.Status)
	}
	modified, err := http.ParseTime(resp.Header.Get("Last-Modified"))
	if err != nil {
		modified = time.Now().UTC()
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		// Without an ETag, the date and size say whether it changed.
		etag = fmt.Sprintf("%d-%d", modified.Unix(), resp.ContentLength)
	}
	info := dumpInfo{name: url, etag: etag, size: resp.ContentLength, modified: modified}

	var body *resumingBody
	open := func(ctx context.Context) (io.ReadCloser, error) {
		want, err := publishedMD5(ctx, url)
		if err != nil {
			return nil, err
		}
		if want == "" {
			logging.Ctx(ctx).Warnf("[dblpindex] no checksum at %s.md5; the dump is checked for length only", url)
		}
		body = &resumingBody{ctx: ctx, url: url, etag: resp.Header.Get("ETag"), size: info.size, hash: md5.New(), wantMD5: want}
		return body, nil
	}
	info.verify = func() error {
		if body == nil {
			return errors.New("dump was never opened")
		}
		return body.verify()
	}
	return info, open, nil
}

// publishedMD5 reads the checksum dblp publishes beside the dump ("<hex>
// dblp.xml.gz"), "" when there is none.
func publishedMD5(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+".md5", nil)
	if err != nil {
		return "", err
	}
	resp, err := urlClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch checksum: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch checksum %s.md5: %s", url, resp.Status)
	}
	line, _ := bufio.NewReader(io.LimitReader(resp.Body, 1024)).ReadString('\n')
	sum := strings.ToLower(strings.TrimSpace(strings.SplitN(strings.TrimSpace(line), " ", 2)[0]))
	if b, err := hex.DecodeString(sum); err != nil || len(b) != md5.Size {
		return "", fmt.Errorf("checksum %s.md5: not an MD5 (%q)", url, line)
	}
	return sum, nil
}

// resumingBody reads the dump over as many connections as it takes: after a
// failure it asks for the rest with a Range request, and If-Range makes sure
// the rest is of the same dump.
type resumingBody struct {
	ctx     context.Context
	url     string
	etag    string // as served; "" when the server sent none
	size    int64  // -1 when unknown
	hash    hash.Hash
	wantMD5 string

	body     io.ReadCloser
	stall    *time.Timer
	cancel   context.CancelFunc
	n        int64
	eof      bool
	failures int
}

func (r *resumingBody) Read(p []byte) (int, error) {
	if r.eof || (r.size >= 0 && r.n >= r.size) {
		r.drop()
		return 0, io.EOF
	}
	for {
		if r.body == nil {
			if err := r.connect(); err != nil {
				return 0, err
			}
		}
		k, err := r.body.Read(p)
		if k > 0 {
			r.n += int64(k)
			r.hash.Write(p[:k])
			r.failures = 0
			r.stall.Reset(urlStallTimeout)
		}
		switch {
		case err == nil:
			return k, nil
		case errors.Is(err, io.EOF) && (r.size < 0 || r.n >= r.size):
			r.drop()
			r.eof = true
			return k, io.EOF
		}
		// A dropped or stalled connection, or one that ended early.
		r.drop()
		if r.ctx.Err() != nil {
			return k, r.ctx.Err()
		}
		logging.Ctx(r.ctx).Warnf("[dblpindex] download interrupted at %s: %v; resuming", humanBytes(r.n), err)
		r.failures++
		if k > 0 {
			return k, nil
		}
	}
}

// connect opens a connection for the rest of the dump, after waiting when
// the previous ones failed.
func (r *resumingBody) connect() error {
	if r.failures > urlMaxRetries {
		return fmt.Errorf("download %s: failed %d times in a row", r.url, r.failures)
	}
	if r.failures > 0 {
		wait := urlRetryWait << (r.failures - 1)
		select {
		case <-time.After(wait):
		case <-r.ctx.Done():
			return r.ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(r.ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		cancel()
		return err
	}
	if r.n > 0 {
		if r.etag == "" {
			cancel()
			return fmt.Errorf("download %s: interrupted, and the server gives no ETag to resume by", r.url)
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", r.n))
		req.Header.Set("If-Range", r.etag)
	}
	resp, err := urlClient.Do(req)
	if err != nil {
		cancel()
		r.failures++
		return r.connect()
	}
	want := http.StatusOK
	if r.n > 0 {
		want = http.StatusPartialContent
	}
	if resp.StatusCode != want {
		resp.Body.Close()
		cancel()
		if r.n > 0 && resp.StatusCode == http.StatusOK {
			return fmt.Errorf("download %s: the dump changed during the build; run again", r.url)
		}
		if resp.StatusCode >= 500 {
			r.failures++
			return r.connect()
		}
		return fmt.Errorf("download %s: %s", r.url, resp.Status)
	}
	if r.etag != "" && resp.Header.Get("ETag") != "" && resp.Header.Get("ETag") != r.etag {
		resp.Body.Close()
		cancel()
		return fmt.Errorf("download %s: the dump changed since it was looked up; run again", r.url)
	}
	r.body, r.cancel = resp.Body, cancel
	r.stall = time.AfterFunc(urlStallTimeout, cancel)
	return nil
}

func (r *resumingBody) drop() {
	if r.body != nil {
		r.stall.Stop()
		r.body.Close()
		r.cancel()
		r.body = nil
	}
}

// Close ends the current connection. The dump can still be read on (verify
// does, for a short tail).
func (r *resumingBody) Close() error {
	r.drop()
	return nil
}

// verify reads whatever short tail the build left unread, then checks that
// the whole dump arrived and matches the published checksum.
func (r *resumingBody) verify() error {
	if r.size >= 0 && r.size-r.n > urlDrainLimit {
		return fmt.Errorf("dump %s: the build stopped %s before its end", r.url, humanBytes(r.size-r.n))
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return fmt.Errorf("dump %s: read to the end: %w", r.url, err)
	}
	if r.size >= 0 && r.n != r.size {
		return fmt.Errorf("dump %s: got %d bytes, want %d", r.url, r.n, r.size)
	}
	if r.wantMD5 != "" {
		if got := hex.EncodeToString(r.hash.Sum(nil)); got != r.wantMD5 {
			return fmt.Errorf("dump %s: MD5 %s, want %s", r.url, got, r.wantMD5)
		}
	}
	return nil
}
