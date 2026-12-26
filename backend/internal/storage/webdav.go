package storage

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"luminavault/backend/internal/domain"
)

func (d *AListDriver) basicAuth(req *http.Request) {
	if d.username != "" {
		req.SetBasicAuth(d.username, d.password)
	}
}

func (d *AListDriver) davRequest(ctx context.Context, method, full string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, d.dav+escapedPath(full), nil)
	if err != nil {
		return nil, err
	}
	d.basicAuth(req)
	if method == "PROPFIND" {
		req.Header.Set("Depth", "0")
	}
	return doRequest(req, nil)
}

func davStatus(resp *http.Response) error {
	if resp.StatusCode == http.StatusNotFound {
		return domain.ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("WebDAV %s failed with status %d", resp.Request.Method, resp.StatusCode)
	}
	return nil
}

func (d *AListDriver) davPut(ctx context.Context, u *upload) error {
	parent := ""
	for _, part := range strings.Split(strings.Trim(path.Dir(u.name), "/"), "/") {
		if part == "" {
			continue
		}
		parent += "/" + part
		resp, err := d.davRequest(ctx, "MKCOL", parent)
		if err != nil {
			return err
		}
		resp.Body.Close()
		// A collection that already exists returns 405.
		if err = davStatus(resp); err != nil && resp.StatusCode != http.StatusMethodNotAllowed {
			return err
		}
	}
	u.replayable = false
	req, body, err := u.request(ctx, d.dav+escapedPath(u.name))
	if err != nil {
		return err
	}
	d.basicAuth(req)
	resp, err := doRequest(req, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return davStatus(resp)
}

func (d *AListDriver) davDelete(ctx context.Context, full string) error {
	resp, err := d.davRequest(ctx, http.MethodDelete, full)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return davStatus(resp)
}

func (d *AListDriver) davPing(ctx context.Context) error {
	resp, err := d.davRequest(ctx, http.MethodHead, d.root)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == 405 || resp.StatusCode == 501 {
		resp, err = d.davRequest(ctx, "PROPFIND", d.root)
		if err != nil {
			return err
		}
		resp.Body.Close()
	}
	return davStatus(resp)
}

func (d *AListDriver) davStat(ctx context.Context, name string) (*domain.StorageObjectInfo, error) {
	full := path.Join(d.root, name)
	info := &domain.StorageObjectInfo{Path: name}
	resp, err := d.davRequest(ctx, http.MethodHead, full)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return info, nil
	}
	if resp.StatusCode == http.StatusOK && resp.ContentLength >= 0 {
		info.Exists, info.Size = true, resp.ContentLength
		info.ETag = resp.Header.Get("ETag")
		info.ContentType = resp.Header.Get("Content-Type")
		info.ModTime, _ = http.ParseTime(resp.Header.Get("Last-Modified"))
		return info, nil
	}
	if err := davStatus(resp); err != nil && resp.StatusCode != 405 && resp.StatusCode != 501 {
		return nil, err
	}
	resp, err = d.davRequest(ctx, "PROPFIND", full)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return info, nil
	}
	if err := davStatus(resp); err != nil {
		return nil, err
	}
	var result struct {
		Props []struct {
			Size   *int64 `xml:"prop>getcontentlength"`
			Status string `xml:"status"`
		} `xml:"response>propstat"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return nil, err
	}
	for _, prop := range result.Props {
		if prop.Size != nil && (prop.Status == "" || strings.Contains(prop.Status, " 200")) {
			info.Size, info.Exists = *prop.Size, true
			return info, nil
		}
	}
	return nil, fmt.Errorf("WebDAV returned no file size")
}
