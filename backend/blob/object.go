package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Object is a blob opened for serving: its properties are known up front and
// its content is read lazily, from whatever offset the reader was last sought
// to, straight off the store. It satisfies io.ReadSeeker, so
// http.ServeContent can answer Range and conditional requests with it without
// the file ever being held in memory.
type Object struct {
	ctx     context.Context
	name    string
	size    int64
	etag    string
	modTime time.Time

	off  int64
	body io.ReadCloser
}

// Open reads a blob's properties and returns an Object positioned at its
// start. No content is transferred until the first Read. ctx bounds every
// request the Object makes, so a client that goes away stops the download.
func Open(ctx context.Context, name string) (*Object, error) {
	if store == nil {
		return nil, errNotConfigured
	}
	info, err := store.Stat(ctx, name)
	if err != nil {
		return nil, err
	}
	o := &Object{ctx: ctx, name: name, size: info.Size, modTime: info.ModTime}
	if info.ETag != "" {
		o.etag = quoteETag(info.ETag)
	}
	return o, nil
}

// quoteETag returns tag as an HTTP entity tag. Stores report ETags quoted or
// not, but the header needs the quotes.
func quoteETag(tag string) string {
	if strings.HasPrefix(tag, `"`) || strings.HasPrefix(tag, `W/"`) {
		return tag
	}
	return `"` + tag + `"`
}

// Size is the blob's length in bytes.
func (o *Object) Size() int64 { return o.size }

// ETag is the blob's entity tag, quoted for use in an HTTP header.
func (o *Object) ETag() string { return o.etag }

// ModTime is when the blob was last written.
func (o *Object) ModTime() time.Time { return o.modTime }

// Read streams from the current offset. The first Read after an Open or a
// Seek opens one read running to the end of the blob; later Reads continue
// on it.
func (o *Object) Read(p []byte) (int, error) {
	if o.off >= o.size {
		return 0, io.EOF
	}
	if o.body == nil {
		rc, err := store.Get(o.ctx, o.name, o.off)
		if err != nil {
			return 0, err
		}
		o.body = rc
	}
	n, err := o.body.Read(p)
	o.off += int64(n)
	return n, err
}

// Seek moves the read offset. Moving it drops any open read; the next Read
// starts a new one from the new offset.
func (o *Object) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = o.off + offset
	case io.SeekEnd:
		next = o.size + offset
	default:
		return 0, fmt.Errorf("blob: invalid whence %d", whence)
	}
	if next < 0 {
		return 0, errors.New("blob: negative position")
	}
	if next != o.off && o.body != nil {
		o.body.Close()
		o.body = nil
	}
	o.off = next
	return next, nil
}

// Close releases any open read.
func (o *Object) Close() error {
	if o.body == nil {
		return nil
	}
	err := o.body.Close()
	o.body = nil
	return err
}
