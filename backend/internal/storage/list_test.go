package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"luminavault/backend/internal/domain"
)

func TestLocalListObjects(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"2026川西/DSC0001.JPG":          "abc",
		"2026川西/DCIM/IMG_1024.HEIC":   "12345",
		"2026川西/.DS_Store":            "skip",
		"2026川西/._IMG_1024.HEIC":      "skip",
		"2026川西/video.mp4.part":       "skip",
		"2026川西/tmp.tmp":              "skip",
		"2026旅行/CLIP.MP4":             "hello world",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	drv, err := NewDriver(domain.StorageEndpoint{
		DriverType: domain.EndpointLocal,
		Config:     map[string]any{"root_path": root},
	})
	if err != nil {
		t.Fatal(err)
	}
	listable, err := EnsureListable(drv)
	if err != nil {
		t.Fatal(err)
	}

	entries, err := listable.ListObjects(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.RelPath)
	}
	sort.Strings(got)
	want := []string{"2026川西/DCIM/IMG_1024.HEIC", "2026川西/DSC0001.JPG", "2026旅行/CLIP.MP4"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v, want %v", got, want)
	}

	sub, err := listable.ListObjects(context.Background(), "2026旅行")
	if err != nil {
		t.Fatal(err)
	}
	if len(sub) != 1 || sub[0].RelPath != "2026旅行/CLIP.MP4" || sub[0].Size != int64(len("hello world")) {
		t.Fatalf("unexpected prefix listing: %+v", sub)
	}
}

func TestS3ListObjectsPaginated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.URL.Query().Get("continuation-token")
		w.Header().Set("Content-Type", "application/xml")
		if tok == "" {
			_, _ = w.Write([]byte(`<ListBucketResult>
				<Name>photos</Name>
				<IsTruncated>true</IsTruncated>
				<NextContinuationToken>page2</NextContinuationToken>
				<Contents><Key>archive/a/</Key><Size>0</Size></Contents>
				<Contents><Key>archive/a/one.jpg</Key><Size>12</Size><LastModified>2026-10-01T00:00:00Z</LastModified></Contents>
				<Contents><Key>archive/a/.DS_Store</Key><Size>5</Size></Contents>
			</ListBucketResult>`))
			return
		}
		_, _ = w.Write([]byte(`<ListBucketResult>
			<Name>photos</Name>
			<IsTruncated>false</IsTruncated>
			<Contents><Key>archive/a/two.mov</Key><Size>345</Size><LastModified>2026-10-02T00:00:00Z</LastModified></Contents>
		</ListBucketResult>`))
	}))
	defer srv.Close()

	drv, err := NewDriver(domain.StorageEndpoint{
		DriverType: domain.EndpointS3,
		Config: map[string]any{
			"endpoint":          srv.URL,
			"bucket":            "photos",
			"prefix":            "archive",
			"access_key_id":     "ak",
			"secret_access_key": "sk",
			"use_path_style":    true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := drv.(*S3Driver).ListObjects(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].RelPath != "a/one.jpg" || entries[1].RelPath != "a/two.mov" || entries[1].Size != 345 {
		t.Fatalf("unexpected S3 entries: %+v", entries)
	}
}

func TestAListListObjectsRESTAndWebDAV(t *testing.T) {
	restSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/fs/list" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if body.Path == "/photos" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": map[string]any{
					"total": 2,
					"content": []map[string]any{
						{"name": "sub", "is_dir": true, "size": 0},
						{"name": "top.jpg", "is_dir": false, "size": 100, "modified": "2026-10-01T00:00:00Z"},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{
				"total": 2,
				"content": []map[string]any{
					{"name": "nested.mp4", "is_dir": false, "size": 2048, "modified": "2026-10-02T00:00:00Z"},
					{"name": "skip.tmp", "is_dir": false, "size": 12},
				},
			},
		})
	}))
	defer restSrv.Close()

	restDrv, err := NewDriver(domain.StorageEndpoint{
		DriverType: domain.EndpointAList,
		Config:     map[string]any{"base_url": restSrv.URL, "root_path": "/photos", "mode": "rest", "token": "t"},
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := restDrv.(*AListDriver).ListObjects(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].RelPath != "top.jpg" || entries[1].RelPath != "sub/nested.mp4" {
		t.Fatalf("unexpected AList REST entries: %+v", entries)
	}

	davSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(207)
		switch r.URL.Path {
		case "/dav/photos":
			_, _ = fmt.Fprint(w, `<multistatus>
				<response><href>/dav/photos/</href><propstat><prop><resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response>
				<response><href>/dav/photos/trip/</href><propstat><prop><resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response>
				<response><href>/dav/photos/root.jpg</href><propstat><prop><getcontentlength>42</getcontentlength></prop><status>HTTP/1.1 200 OK</status></propstat></response>
			</multistatus>`)
		default:
			_, _ = fmt.Fprint(w, `<multistatus>
				<response><href>/dav/photos/trip/</href><propstat><prop><resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response>
				<response><href>/dav/photos/trip/day1.heic</href><propstat><prop><getcontentlength>777</getcontentlength></prop><status>HTTP/1.1 200 OK</status></propstat></response>
			</multistatus>`)
		}
	}))
	defer davSrv.Close()

	davDrv, err := NewDriver(domain.StorageEndpoint{
		DriverType: domain.EndpointAList,
		Config:     map[string]any{"base_url": davSrv.URL, "root_path": "/photos", "mode": "webdav"},
	})
	if err != nil {
		t.Fatal(err)
	}
	davEntries, err := davDrv.(*AListDriver).ListObjects(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(davEntries) != 2 || davEntries[0].RelPath != "root.jpg" || davEntries[1].RelPath != "trip/day1.heic" || davEntries[1].Size != 777 {
		t.Fatalf("unexpected WebDAV entries: %+v", davEntries)
	}
}
