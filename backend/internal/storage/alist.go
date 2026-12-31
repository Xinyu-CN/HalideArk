package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"luminavault/backend/internal/domain"
)

type AListDriver struct {
	base, root, mode, dav string
	username, password    string
	allowPrivate          bool
	client                *http.Client
	mu                    sync.RWMutex
	token                 string
}

func newAList(config map[string]any) (domain.StorageDriver, error) {
	base := strings.TrimRight(setting(config, "base_url"), "/")
	if !httpURL(base) || strings.Contains(base, "?") {
		return nil, errors.New("invalid AList base_url")
	}
	mode := setting(config, "mode")
	switch mode {
	case "":
		mode = "auto"
	case "auto", "rest", "webdav":
	default:
		return nil, errors.New("invalid AList mode")
	}
	root, err := prefixPath(setting(config, "root_path"))
	if err != nil {
		return nil, err
	}
	dav := setting(config, "webdav_path")
	if dav == "" {
		dav = "/dav"
	}
	dav, err = prefixPath(dav)
	if err != nil {
		return nil, err
	}
	allowPrivate := hostIsLocalOrPrivate(base)
	if err := validateTargetURLSafety(base, allowPrivate); err != nil {
		return nil, fmt.Errorf("invalid AList base_url: %w", err)
	}
	client := alistPublicClient
	if allowPrivate {
		client = alistPrivateClient
	}
	return &AListDriver{
		base: base, root: "/" + root, mode: mode, dav: strings.TrimRight(base+"/"+escapedPath(dav), "/"),
		username: setting(config, "username"), password: setting(config, "password"), token: setting(config, "token"),
		allowPrivate: allowPrivate, client: client,
	}, nil
}

func (*AListDriver) Type() domain.EndpointType { return domain.EndpointAList }

var errUnsupported = errors.New("AList REST endpoint unavailable")
var errRouteMissing = fmt.Errorf("%w: HTTP 404", errUnsupported)

func (d *AListDriver) fallback(err error) bool {
	return d.mode == "webdav" || (d.mode == "auto" && errors.Is(err, errUnsupported))
}

func alistStatus(code int, message string) error {
	lower := strings.ToLower(message)
	switch {
	case code == 401:
		return domain.ErrUnauthorized
	case code == 403:
		return domain.ErrForbidden
	case code == 405 || code == 501 || strings.Contains(lower, "not supported") || strings.Contains(lower, "unsupported"):
		return errUnsupported
	case strings.Contains(lower, "object not found"), strings.Contains(lower, "file not found"), strings.Contains(lower, "no such file"):
		return domain.ErrNotFound
	case code == 404:
		return errRouteMissing
	}
	return fmt.Errorf("AList request failed with code %d", code)
}

// call handles both HTTP status codes and AList's JSON status envelope.
func (d *AListDriver) call(ctx context.Context, route, token string, in, out any) error {
	var req *http.Request
	var err error
	var body *uploadBody
	if upload, ok := in.(*upload); ok {
		req, body, err = upload.request(ctx, d.base+route)
		if err != nil {
			return err
		}
		req.Header.Set("File-Path", url.PathEscape(upload.name))
	} else {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, d.base+route, bytes.NewReader(data))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	resp, err := doRequestWithClient(d.client, req, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return alistStatus(resp.StatusCode, "")
	}
	var envelope struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope)
	if errors.Is(err, io.EOF) && out == nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("invalid AList response: %w", err)
	}
	if envelope.Code != 200 {
		return alistStatus(envelope.Code, envelope.Message)
	}
	if out == nil {
		return nil
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return errors.New("missing AList metadata")
	}
	return json.Unmarshal(envelope.Data, out)
}

// A concurrent caller may have already refreshed the rejected token.
func (d *AListDriver) auth(ctx context.Context, rejected string) (string, error) {
	d.mu.RLock()
	token := d.token
	d.mu.RUnlock()
	if token != rejected || d.username == "" {
		return token, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.token != rejected {
		return d.token, nil
	}
	var login struct {
		Token string `json:"token"`
	}
	err := d.call(ctx, "/api/auth/login", "", map[string]string{"username": d.username, "password": d.password}, &login)
	if err != nil {
		return "", err
	}
	if login.Token == "" {
		return "", errors.New("AList login returned no token")
	}
	d.token = login.Token
	return d.token, nil
}

func (d *AListDriver) rest(ctx context.Context, route string, in, out any) error {
	if d.mode == "webdav" {
		return errUnsupported
	}
	token, err := d.auth(ctx, "")
	if err != nil {
		return err
	}
	err = d.call(ctx, route, token, in, out)
	if errors.Is(err, domain.ErrUnauthorized) && d.username != "" {
		token, err = d.auth(ctx, token)
		if err == nil {
			err = d.call(ctx, route, token, in, out)
		}
	}
	if route == "/api/fs/get" && d.mode == "rest" && errors.Is(err, errRouteMissing) {
		return domain.ErrNotFound
	}
	return err
}

func (d *AListDriver) Put(ctx context.Context, name string, r io.Reader, size int64, contentType string) error {
	name, err := relative(name)
	if err != nil {
		return err
	}
	if size < 0 {
		return errors.New("AList upload requires a known size")
	}
	u := &upload{name: path.Join(d.root, name), r: r, size: size, contentType: contentType}
	defer u.cleanup()
	u.replayable = d.mode == "auto" || (d.mode == "rest" && d.username != "")
	err = d.rest(ctx, "/api/fs/put", u, nil)
	if !d.fallback(err) {
		return err
	}
	return d.davPut(ctx, u)
}

func (d *AListDriver) metadata(ctx context.Context, name string) (*domain.StorageObjectInfo, error) {
	var obj struct {
		Size     int64  `json:"size"`
		RawURL   string `json:"raw_url"`
		IsDir    bool   `json:"is_dir"`
		Modified string `json:"modified"`
	}
	err := d.rest(ctx, "/api/fs/get", map[string]string{"path": path.Join(d.root, name)}, &obj)
	if errors.Is(err, domain.ErrNotFound) {
		return &domain.StorageObjectInfo{Path: name}, nil
	}
	if err != nil {
		return nil, err
	}
	if obj.IsDir {
		return nil, errors.New("AList object is a directory")
	}
	modified, _ := time.Parse(time.RFC3339Nano, obj.Modified)
	return &domain.StorageObjectInfo{Path: name, Exists: true, Size: obj.Size, RawURL: obj.RawURL, ModTime: modified}, nil
}

func (d *AListDriver) Stat(ctx context.Context, name string) (*domain.StorageObjectInfo, error) {
	name, err := relative(name)
	if err != nil {
		return nil, err
	}
	info, err := d.metadata(ctx, name)
	if d.fallback(err) {
		return d.davStat(ctx, name)
	}
	return info, err
}

func (d *AListDriver) PresignGet(ctx context.Context, name string, _ time.Duration) (string, bool, error) {
	name, err := relative(name)
	if err != nil {
		return "", false, err
	}
	info, err := d.metadata(ctx, name)
	if d.fallback(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Exists {
		return "", false, domain.ErrNotFound
	}
	if info.RawURL == "" {
		return "", false, nil
	}
	if !httpURL(info.RawURL) {
		return "", false, errors.New("invalid AList raw URL")
	}
	if err := validateTargetURLSafety(info.RawURL, d.allowPrivate); err != nil {
		return "", false, err
	}
	// The backing provider controls expiration of raw links.
	return info.RawURL, true, nil
}

func (*AListDriver) PublicURL(string) (string, bool) { return "", false }

func (d *AListDriver) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	r, _, err := d.download(ctx, name, "", 0, -1)
	return r, err
}

func (d *AListDriver) OpenRange(ctx context.Context, name string, start, end int64) (io.ReadCloser, int64, error) {
	span, err := rangeHeader(start, end)
	if err != nil {
		return nil, -1, err
	}
	return d.download(ctx, name, span, start, end)
}

func (d *AListDriver) download(ctx context.Context, name, span string, start, end int64) (io.ReadCloser, int64, error) {
	name, err := relative(name)
	if err != nil {
		return nil, -1, err
	}
	raw, direct, err := d.PresignGet(ctx, name, 0)
	if err != nil {
		return nil, -1, err
	}
	if !direct {
		if d.mode == "rest" {
			return nil, -1, errors.New("AList returned no raw URL")
		}
		raw = d.dav + escapedPath(path.Join(d.root, name))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, -1, err
	}
	if !direct {
		d.basicAuth(req)
	}
	req.Header.Set("Accept-Encoding", "identity")
	if span != "" {
		req.Header.Set("Range", span)
	}
	resp, err := doRequestWithClient(d.client, req, nil)
	if err != nil {
		return nil, -1, err
	}
	if span == "" && resp.StatusCode == http.StatusOK {
		return resp.Body, resp.ContentLength, nil
	}
	if span != "" && resp.StatusCode == http.StatusPartialContent {
		total, err := rangeTotal(resp.Header.Get("Content-Range"), start, end)
		if err == nil {
			return resp.Body, total, nil
		}
		resp.Body.Close()
		return nil, -1, err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, -1, domain.ErrNotFound
	}
	return nil, -1, fmt.Errorf("unexpected AList download status %d", resp.StatusCode)
}

func (d *AListDriver) Delete(ctx context.Context, name string) error {
	name, err := relative(name)
	if err != nil {
		return err
	}
	full := path.Join(d.root, name)
	err = d.rest(ctx, "/api/fs/remove", map[string]any{"dir": path.Dir(full), "names": []string{path.Base(full)}}, nil)
	if !d.fallback(err) {
		return err
	}
	return d.davDelete(ctx, full)
}

func (d *AListDriver) Ping(ctx context.Context) error {
	err := d.rest(ctx, "/api/fs/list", map[string]any{"path": d.root, "page": 1, "per_page": 1}, nil)
	if !d.fallback(err) {
		return err
	}
	return d.davPing(ctx)
}
