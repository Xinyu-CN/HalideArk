package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"luminavault/backend/internal/domain"
)

const alistName = "川西/slide #1.jpg"
const alistData = "0123456789"

func TestAListREST(t *testing.T) {
	var logins, puts, gets atomic.Int32
	var removed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/raw" {
			if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.URL.Query().Get("signed") != "ok" {
				t.Error("invalid direct GET")
			}
			http.ServeContent(w, r, "slide.jpg", time.Time{}, strings.NewReader(alistData))
			return
		}
		if r.URL.Path != "/api/fs/put" && r.Method != "POST" {
			t.Errorf("method %s", r.Method)
		}
		token := r.Header.Get("Authorization")
		if r.URL.Path != "/api/auth/login" && token != "token"+strconv.Itoa(int(logins.Load())) {
			t.Errorf("unexpected token %q", token)
		}
		switch r.URL.Path {
		case "/api/auth/login":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["username"] != "user" || body["password"] != "pass" {
				t.Error("invalid login body")
			}
			fmt.Fprintf(w, `{"code":200,"data":{"token":"token%d"}}`, logins.Add(1))
			return
		case "/api/fs/list":
			var body struct{ Path string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Path != "/vault" {
				t.Errorf("list path %q", body.Path)
			}
		case "/api/fs/put":
			p, err := url.PathUnescape(r.Header.Get("File-Path"))
			b, readErr := io.ReadAll(r.Body)
			if err != nil || p != "/vault/"+alistName || r.Method != "PUT" || readErr != nil || string(b) != alistData || r.ContentLength != 10 {
				t.Errorf("upload %q length %d body %q: %v", p, r.ContentLength, b, readErr)
			}
			if puts.Add(1) == 1 {
				w.WriteHeader(401)
				return
			}
		case "/api/fs/get":
			var body struct{ Path string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Path != "/vault/"+alistName {
				t.Errorf("get path %q", body.Path)
			}
			if gets.Add(1) == 1 {
				io.WriteString(w, `{"code":401,"message":"expired"}`)
			} else if removed.Load() {
				io.WriteString(w, `{"code":500,"message":"failed get: object not found"}`)
			} else {
				fmt.Fprintf(w, `{"code":200,"data":{"raw_url":"http://%s/raw?signed=ok","size":10,"is_dir":false}}`, r.Host)
			}
			return
		case "/api/fs/remove":
			var body struct {
				Dir   string
				Names []string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Dir != "/vault/川西" || !slices.Equal(body.Names, []string{"slide #1.jpg"}) {
				t.Errorf("remove %+v", body)
			}
			removed.Store(true)
		default:
			t.Errorf("unknown endpoint %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, `{"code":200}`)
	}))
	defer server.Close()
	ctx := t.Context()
	d := testDriver(t, domain.EndpointAList, map[string]any{
		"base_url": server.URL, "username": "user", "password": "pass", "root_path": "/vault/", "mode": "rest",
	})
	if err := d.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	spool := t.TempDir()
	t.Setenv("TMPDIR", spool)
	if err := d.Put(ctx, alistName, io.LimitReader(strings.NewReader(alistData), 10), 10, "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(spool); err != nil || len(files) != 0 {
		t.Fatalf("upload files %+v: %v", files, err)
	}
	info, err := d.Stat(ctx, alistName)
	if err != nil || !info.Exists || info.Size != 10 {
		t.Fatalf("metadata %+v: %v", info, err)
	}
	if direct, ok, err := d.PresignGet(ctx, alistName, time.Minute); err != nil || !ok || direct != server.URL+"/raw?signed=ok" {
		t.Fatalf("raw URL not returned: %v", err)
	}
	r, err := d.Open(ctx, alistName)
	expectRead(t, r, err, alistData)
	r, total, err := d.OpenRange(ctx, alistName, 2, 6)
	expectRead(t, r, err, "23456")
	if total != 10 {
		t.Fatalf("total size %d", total)
	}
	if err := d.Delete(ctx, alistName); err != nil {
		t.Fatal(err)
	}
	if info, err := d.Stat(ctx, alistName); err != nil || info.Exists {
		t.Fatalf("stat after delete %+v: %v", info, err)
	}
	if logins.Load() != 3 || puts.Load() != 2 {
		t.Fatalf("logins %d, puts %d", logins.Load(), puts.Load())
	}
}

func TestAListTokenConcurrencyAndRetryLimit(t *testing.T) {
	var logins, calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			logins.Add(1)
			io.WriteString(w, `{"code":200,"data":{"token":"current"}}`)
			return
		}
		calls.Add(1)
		if r.Header.Get("Authorization") != "current" || r.URL.Path == "/api/fs/list" {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"code":200,"data":{"size":12}}`)
	}))
	defer server.Close()
	d := testDriver(t, domain.EndpointAList, map[string]any{"base_url": server.URL, "username": "user", "token": "old"})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if info, err := d.Stat(t.Context(), "photo"); err != nil || info.Size != 12 {
				t.Errorf("concurrent stat: %+v, %v", info, err)
			}
		})
	}
	wg.Wait()
	if logins.Load() != 1 {
		t.Errorf("concurrent logins: %d", logins.Load())
	}
	calls.Store(0)
	if err := d.Ping(t.Context()); !errors.Is(err, domain.ErrUnauthorized) || calls.Load() != 2 {
		t.Errorf("retry count %d: %v", calls.Load(), err)
	}
}

func TestAListWebDAV(t *testing.T) {
	for _, tc := range []struct {
		mode, path         string
		propfind, login404 bool
	}{
		{"webdav", "/dav", false, false}, {"auto", "/custom", true, true}, {"auto", "/dav", false, false},
	} {
		t.Run(tc.mode+tc.path, func(t *testing.T) {
			var mu sync.Mutex
			var collections []string
			var stored string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if strings.HasPrefix(r.URL.Path, "/api/") {
					if tc.mode == "webdav" {
						t.Error("unexpected REST call")
					}
					if tc.login404 {
						if r.URL.Path != "/api/auth/login" {
							t.Errorf("unexpected REST request %q", r.URL.Path)
						}
						w.WriteHeader(404)
					} else {
						if r.Header.Get("Authorization") != "static" {
							t.Error("expected static token")
						}
						io.Copy(io.Discard, r.Body)
						w.WriteHeader(405)
					}
					return
				}
				user, password, ok := r.BasicAuth()
				if !ok || user != "davuser" || password != "secret" {
					t.Error("invalid Basic Auth")
				}
				if r.Method == "MKCOL" {
					collections = append(collections, r.URL.Path)
					if len(collections) == 1 {
						w.WriteHeader(405)
					} else {
						w.WriteHeader(201)
					}
					return
				}
				if r.URL.Path == tc.path+"/vault" && r.Method == "HEAD" {
					return
				}
				if r.URL.Path != tc.path+"/vault/"+alistName {
					t.Errorf("WebDAV path %q", r.URL.Path)
				}
				switch r.Method {
				case "PUT":
					b, err := io.ReadAll(r.Body)
					if err != nil || r.ContentLength != 10 || string(b) != alistData {
						t.Errorf("PUT %q: %v", b, err)
					}
					stored = string(b)
					w.WriteHeader(201)
				case "HEAD":
					if stored == "" {
						w.WriteHeader(404)
						return
					}
					if tc.propfind {
						w.WriteHeader(405)
						return
					}
					w.Header().Set("Content-Length", strconv.Itoa(len(stored)))
				case "PROPFIND":
					if r.Header.Get("Depth") != "0" {
						t.Error("unbounded PROPFIND")
					}
					w.WriteHeader(207)
					fmt.Fprintf(w, `<D:multistatus xmlns:D="DAV:"><D:response><D:propstat><D:prop><D:getcontentlength>%d</D:getcontentlength></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`, len(stored))
				case "GET":
					http.ServeContent(w, r, "photo.jpg", time.Time{}, strings.NewReader(stored))
				case "DELETE":
					stored = ""
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			config := map[string]any{"base_url": server.URL, "username": "davuser", "password": "secret", "root_path": "vault", "mode": tc.mode}
			if tc.path != "/dav" {
				config["webdav_path"] = tc.path
			}
			if !tc.login404 {
				config["token"] = "static"
			}
			d := testDriver(t, domain.EndpointAList, config)
			ctx := t.Context()
			if err := d.Ping(ctx); err != nil {
				t.Fatal(err)
			}
			putString(t, d, alistName, alistData)
			if info, err := d.Stat(ctx, alistName); err != nil || !info.Exists || info.Size != 10 {
				t.Fatalf("DAV stat %+v: %v", info, err)
			}
			if _, ok, err := d.PresignGet(ctx, alistName, time.Minute); ok || err != nil {
				t.Fatalf("unexpected DAV redirect: %v", err)
			}
			r, err := d.Open(ctx, alistName)
			expectRead(t, r, err, alistData)
			r, size, err := d.OpenRange(ctx, alistName, 7, -1)
			expectRead(t, r, err, "789")
			if size != 10 {
				t.Fatalf("size %d", size)
			}
			if err := d.Delete(ctx, alistName); err != nil {
				t.Fatal(err)
			}
			if info, err := d.Stat(ctx, alistName); err != nil || info.Exists {
				t.Fatalf("deleted file %+v: %v", info, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(collections, []string{tc.path + "/vault", tc.path + "/vault/川西"}) {
				t.Errorf("MKCOL paths %v", collections)
			}
		})
	}
}

func TestAListSSRFAndCachedDriverBuilder(t *testing.T) {
	for _, blocked := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://100.100.100.200/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://[fe80::1]/secret",
	} {
		if err := validateTargetURLSafety(blocked, true); !errors.Is(err, errBlockedStorageAddress) {
			t.Errorf("expected metadata URL %q blocked even when allowPrivate=true, got %v", blocked, err)
		}
	}
	if err := validateTargetURLSafety("http://10.0.0.1/file", false); !errors.Is(err, errBlockedStorageAddress) {
		t.Errorf("expected private URL blocked when allowPrivate=false, got %v", err)
	}
	if err := validateTargetURLSafety("http://192.168.1.20:5244/raw", true); err != nil {
		t.Errorf("expected LAN URL allowed when allowPrivate=true, got %v", err)
	}

	var calls atomic.Int32
	builder := NewCachedDriverBuilder(func(ep domain.StorageEndpoint) (domain.StorageDriver, error) {
		calls.Add(1)
		return NewDriver(ep)
	})
	now := time.Now()
	ep := domain.StorageEndpoint{
		ID:         "ep-1",
		DriverType: domain.EndpointLocal,
		Config:     map[string]any{"root_path": t.TempDir()},
		UpdatedAt:  now,
	}
	d1, err := builder(ep)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := builder(ep)
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 || calls.Load() != 1 {
		t.Fatalf("expected cached driver reuse, got calls=%d", calls.Load())
	}
	ep.Config = map[string]any{"root_path": t.TempDir()}
	d3, err := builder(ep)
	if err != nil {
		t.Fatal(err)
	}
	if d3 == d1 || calls.Load() != 2 {
		t.Fatalf("expected config change to invalidate cache, got calls=%d", calls.Load())
	}
}
