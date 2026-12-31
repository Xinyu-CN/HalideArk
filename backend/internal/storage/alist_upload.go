package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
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
	tmpDir := currentTempDir()
	if tmpDir != "" {
		_ = os.MkdirAll(tmpDir, 0o700)
	}
	f, err := os.CreateTemp(tmpDir, "lumina-upload-*")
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

var errBlockedStorageAddress = errors.New("blocked unsafe storage target address")

var alibabaMetadataIP = netip.MustParseAddr("100.100.100.200")

func isMetadataOrLinkLocalAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() ||
		ip.IsUnspecified() ||
		ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip == alibabaMetadataIP
}

func isPrivateOrLoopbackAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate()
}

func hostIsLocalOrPrivate(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".lan") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return isPrivateOrLoopbackAddr(ip)
	}
	return false
}

func validateTargetURLSafety(targetURL string, allowPrivate bool) error {
	u, err := url.Parse(targetURL)
	if err != nil {
		return err
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "metadata.google.internal" || host == "metadata" {
		return errBlockedStorageAddress
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if isMetadataOrLinkLocalAddr(ip) {
			return errBlockedStorageAddress
		}
		if !allowPrivate && isPrivateOrLoopbackAddr(ip) {
			return errBlockedStorageAddress
		}
	}
	return nil
}

func newAListHTTPClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %s", host)
			}
			for _, ip := range ips {
				if isMetadataOrLinkLocalAddr(ip) {
					return nil, errBlockedStorageAddress
				}
				if !allowPrivate && isPrivateOrLoopbackAddr(ip) {
					return nil, errBlockedStorageAddress
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].Unmap().String(), port))
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if err := validateTargetURLSafety(req.URL.String(), allowPrivate); err != nil {
				return err
			}
			if len(via) > 0 {
				prev := via[len(via)-1].URL
				if !strings.EqualFold(prev.Scheme, req.URL.Scheme) || !strings.EqualFold(prev.Host, req.URL.Host) {
					req.Header.Del("Authorization")
				}
			}
			return nil
		},
	}
}

var (
	alistPublicClient  = newAListHTTPClient(false)
	alistPrivateClient = newAListHTTPClient(true)
)

func doRequestWithClient(client *http.Client, req *http.Request, body *uploadBody) (*http.Response, error) {
	if client == nil {
		client = alistPrivateClient
	}
	resp, err := client.Do(req)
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

func doRequest(req *http.Request, body *uploadBody) (*http.Response, error) {
	return doRequestWithClient(alistPrivateClient, req, body)
}
