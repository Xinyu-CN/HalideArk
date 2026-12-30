package storage

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"luminavault/backend/internal/domain"
)

func mockS3(t *testing.T, handler http.HandlerFunc) *S3Driver {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return testDriver(t, domain.EndpointS3, map[string]any{
		"endpoint": server.URL, "bucket": "photos", "prefix": "/originals/",
		"access_key_id": "example", "secret_access_key": "example-secret",
		"use_path_style": true, "public_cdn_url": "https://cdn.example.com/edge/",
	}).(*S3Driver)
}

func TestS3Driver(t *testing.T) {
	const name, data = "川西/slide #1.jpg", "0123456789"
	var mu sync.Mutex
	var stored string
	d := mockS3(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !strings.Contains(r.Header.Get("Authorization"), "/auto/s3/aws4_request") {
			t.Error("unsigned S3 request")
		}
		if r.URL.Query().Get("list-type") == "2" {
			if r.URL.Query().Get("max-keys") != "1" {
				t.Error("unbounded list request")
			}
			io.WriteString(w, "<ListBucketResult/>")
			return
		}
		if r.URL.Path != "/photos/originals/"+name {
			t.Errorf("object path %q", r.URL.Path)
		}
		switch r.Method {
		case http.MethodPut:
			b, err := io.ReadAll(r.Body)
			if err != nil || string(b) != data || r.ContentLength != 10 || r.Header.Get("Content-Type") != "image/jpeg" {
				t.Errorf("S3 upload %q length %d: %v", b, r.ContentLength, err)
			}
			stored = string(b)
		case http.MethodHead:
			if stored == "" {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(stored)))
			w.Header().Set("ETag", `"abc"`)
		case http.MethodGet:
			if span := r.Header.Get("Range"); span != "" && span != "bytes=2-6" && span != "bytes=7-" {
				t.Errorf("range %q", span)
			}
			http.ServeContent(w, r, name, time.Time{}, strings.NewReader(stored))
		case http.MethodDelete:
			stored = ""
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s", r.Method)
			w.WriteHeader(400)
		}
	})
	ctx := t.Context()
	if err := d.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Put(ctx, name, io.LimitReader(strings.NewReader(data), 10), 10, "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	info, err := d.Stat(ctx, name)
	if err != nil || !info.Exists || info.Size != 10 || info.ETag != `"abc"` {
		t.Fatalf("S3 stat %+v: %v", info, err)
	}
	r, err := d.Open(ctx, name)
	expectRead(t, r, err, data)
	r, total, err := d.OpenRange(ctx, name, 2, 6)
	expectRead(t, r, err, "23456")
	if total != 10 {
		t.Fatalf("total size %d", total)
	}
	r, total, err = d.OpenRange(ctx, name, 7, -1)
	expectRead(t, r, err, "789")
	if total != 10 {
		t.Fatalf("total size %d", total)
	}
	download, ok, err := d.PresignGet(ctx, name, 2*time.Minute)
	u, parseErr := url.Parse(download)
	if !ok || err != nil || parseErr != nil || u.Path != "/photos/originals/"+name || u.Query().Get("X-Amz-Signature") == "" || u.Query().Get("X-Amz-Expires") != "120" {
		t.Fatalf("invalid S3 presign: %v, %v", err, parseErr)
	}
	if cdn, ok := d.PublicURL(name); !ok || cdn != "https://cdn.example.com/edge/originals/%E5%B7%9D%E8%A5%BF/slide%20%231.jpg" {
		t.Errorf("CDN URL %q", cdn)
	}
	stripped := testDriver(t, domain.EndpointS3, map[string]any{
		"endpoint": "https://s3.example.com", "bucket": "photos", "prefix": "/originals/",
		"access_key_id": "example", "secret_access_key": "example-secret",
		"public_cdn_url": "https://cdn.example.com/originals/", "cdn_strip_prefix": true,
	}).(*S3Driver)
	if cdn, ok := stripped.PublicURL(name); !ok || cdn != "https://cdn.example.com/originals/%E5%B7%9D%E8%A5%BF/slide%20%231.jpg" {
		t.Errorf("stripped CDN URL %q", cdn)
	}
	if _, ok := d.PublicURL("../escape"); ok {
		t.Error("accepted traversal")
	}
	if err := d.Delete(ctx, name); err != nil {
		t.Fatal(err)
	}
	if info, err := d.Stat(ctx, name); err != nil || info.Exists {
		t.Fatalf("stat after deletion %+v: %v", info, err)
	}
}

func TestS3Multipart(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail=%t", fail), func(t *testing.T) {
			var mu sync.Mutex
			var data string
			var aborted, completed bool
			d := mockS3(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				q := r.URL.Query()
				switch {
				case q.Has("uploads"):
					io.WriteString(w, `<InitiateMultipartUploadResult><UploadId>id</UploadId></InitiateMultipartUploadResult>`)
				case q.Get("uploadId") != "id":
					t.Error("missing upload id")
					w.WriteHeader(400)
				case r.Method == "PUT":
					b, err := io.ReadAll(r.Body)
					if err != nil || len(b) > 4 {
						t.Errorf("part %q: %v", b, err)
					}
					data += string(b)
					if fail && q.Get("partNumber") == "2" {
						w.WriteHeader(403)
						return
					}
					w.Header().Set("ETag", `"part"`)
				case r.Method == "POST":
					completed = true
					io.WriteString(w, "<CompleteMultipartUploadResult/>")
				case r.Method == "DELETE":
					aborted = true
					w.WriteHeader(204)
				}
			})
			key := "originals/video.mov"
			err := d.multipart(t.Context(), &key, strings.NewReader("0123456789"), 10, 4, "video/quicktime")
			mu.Lock()
			defer mu.Unlock()
			if (err != nil) != fail || aborted != fail || completed == fail || (!fail && data != "0123456789") {
				t.Fatalf("data %q, abort %t, complete %t: %v", data, aborted, completed, err)
			}
		})
	}
}

func TestS3RejectsIncorrectRanges(t *testing.T) {
	d := mockS3(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=2-4" {
			w.Header().Set("Content-Range", "bytes 0-2/10")
			w.WriteHeader(http.StatusPartialContent)
			io.WriteString(w, "012")
			return
		}
		io.WriteString(w, "0123456789")
	})
	for _, end := range []int64{4, -1} {
		if r, _, err := d.OpenRange(t.Context(), "file", 2, end); err == nil {
			r.Close()
			t.Fatalf("accepted incorrect partial response for end %d", end)
		}
	}
}
