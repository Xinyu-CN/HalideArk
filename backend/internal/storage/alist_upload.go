package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
)

// A 401 or an unsupported endpoint can arrive after any number of bytes.
// Rewind files directly. For a one-way stream, replay the consumed prefix
// from disk and keep streaming the unread tail from the original reader.
type upload struct {
	name, contentType string
	size              int64
	r                 io.Reader
	replayable        bool
	offset            int64
	seek              io.ReadSeeker
	spool             *os.File
}

func (u *upload) cleanup() {
	if u.spool != nil {
		u.spool.Close()
		os.Remove(u.spool.Name())
	}
}

func (u *upload) reader() (io.Reader, error) {
	if u.seek != nil {
		_, err := u.seek.Seek(u.offset, io.SeekStart)
		return u.seek, err
	}
	if u.spool != nil {
		n, err := u.spool.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		return io.MultiReader(io.NewSectionReader(u.spool, 0, n), u.r), nil
	}
	if !u.replayable {
		return u.r, nil
	}
	if s, ok := u.r.(io.ReadSeeker); ok {
		if offset, err := s.Seek(0, io.SeekCurrent); err == nil {
			u.seek, u.offset = s, offset
			return s, nil
		}
	}
	f, err := os.CreateTemp("", "lumina-upload-*")
	if err != nil {
		return nil, err
	}
	u.spool = f
	u.r = io.TeeReader(u.r, f)
	return u.r, nil
}

// net/http can close the request body asynchronously after Do returns.
// Wait before rewinding the stream or removing its temporary file.
type uploadBody struct {
	io.Reader
	done chan struct{}
	once sync.Once
}

func (b *uploadBody) Close() error {
	b.once.Do(func() { close(b.done) })
	return nil
}

func (u *upload) request(ctx context.Context, target string) (*http.Request, *uploadBody, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, nil)
	if err != nil {
		return nil, nil, err
	}
	req.ContentLength = u.size
	if u.contentType != "" {
		req.Header.Set("Content-Type", u.contentType)
	} else {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	if u.size == 0 {
		req.Body = http.NoBody
		return req, nil, nil
	}
	reader, err := u.reader()
	if err != nil {
		return nil, nil, err
	}
	body := &uploadBody{Reader: contextReader{ctx, reader}, done: make(chan struct{})}
	req.Body = body
	return req, body, nil
}

func doRequest(req *http.Request, body *uploadBody) (*http.Response, error) {
	resp, err := http.DefaultClient.Do(req)
	if body != nil {
		<-body.done
	}
	// Transport errors may contain a provider's signed URL. Do not persist it.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return resp, err
}
