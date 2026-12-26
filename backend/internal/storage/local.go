package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"luminavault/backend/internal/domain"
)

type LocalDriver struct{ root string }

var _ domain.ReadSeekDriver = (*LocalDriver)(nil)

func newLocal(config map[string]any) (domain.StorageDriver, error) {
	root := setting(config, "root_path")
	if root == "" {
		root = setting(config, "root")
	}
	if root == "" {
		return nil, errors.New("local storage requires root_path")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	return &LocalDriver{root: root}, nil
}

func (*LocalDriver) Type() domain.EndpointType { return domain.EndpointLocal }

func (d *LocalDriver) resolve(ctx context.Context, name string) (*os.Root, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	name, err := relative(name)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(d.root)
	if err != nil {
		// An unavailable mount is an endpoint failure, not a missing object.
		return nil, "", fmt.Errorf("open storage root: %v", err)
	}
	return root, name, nil
}

func tempFile(dir *os.Root) (*os.File, string, error) {
	name := ".lumina-" + rand.Text()
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	return f, name, err
}

func (d *LocalDriver) Put(ctx context.Context, name string, r io.Reader, size int64, _ string) error {
	root, name, err := d.resolve(ctx, name)
	if err != nil {
		return err
	}
	defer root.Close()
	parent := filepath.Dir(name)
	if err := root.MkdirAll(parent, 0750); err != nil {
		return err
	}
	// Pin the parent directory for the whole write, including cleanup and rename.
	dir, err := root.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, tmp, err := tempFile(dir)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	n, err := io.Copy(f, contextReader{ctx, r})
	if err == nil && size >= 0 && n != size {
		err = fmt.Errorf("wrote %d bytes, expected %d", n, size)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dir.Rename(tmp, filepath.Base(name)); err != nil {
		return err
	}
	handle, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer handle.Close()
	return handle.Sync()
}

func (d *LocalDriver) OpenReadSeeker(ctx context.Context, name string) (io.ReadSeekCloser, int64, error) {
	root, name, err := d.resolve(ctx, name)
	if err != nil {
		return nil, -1, err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, -1, err
	}
	stat, err := f.Stat()
	if err == nil && !stat.Mode().IsRegular() {
		err = errors.New("storage object is not a regular file")
	}
	if err != nil {
		f.Close()
		return nil, -1, err
	}
	return f, stat.Size(), nil
}

func (d *LocalDriver) Open(ctx context.Context, name string) (io.ReadCloser, error) {
	f, _, err := d.OpenReadSeeker(ctx, name)
	return f, err
}

func (d *LocalDriver) OpenRange(ctx context.Context, name string, start, end int64) (io.ReadCloser, int64, error) {
	if _, err := rangeHeader(start, end); err != nil {
		return nil, -1, err
	}
	f, size, err := d.OpenReadSeeker(ctx, name)
	if err != nil {
		return nil, -1, err
	}
	if start >= size || end >= size {
		f.Close()
		return nil, size, errors.New("byte range outside file")
	}
	if end < 0 {
		end = size - 1
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		f.Close()
		return nil, size, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(f, end-start+1), f}, size, nil
}

func (d *LocalDriver) Stat(ctx context.Context, name string) (*domain.StorageObjectInfo, error) {
	root, name, err := d.resolve(ctx, name)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Stat(name)
	if errors.Is(err, os.ErrNotExist) {
		return &domain.StorageObjectInfo{Path: name}, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("storage object is not a regular file")
	}
	return &domain.StorageObjectInfo{Path: name, Exists: true, Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

func (d *LocalDriver) Delete(ctx context.Context, name string) error {
	root, name, err := d.resolve(ctx, name)
	if err != nil {
		return err
	}
	defer root.Close()
	fi, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return errors.New("cannot delete a storage directory")
	}
	return root.Remove(name)
}

func (*LocalDriver) PresignGet(context.Context, string, time.Duration) (string, bool, error) {
	return "", false, nil
}

func (*LocalDriver) PublicURL(string) (string, bool) { return "", false }

func (d *LocalDriver) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(d.root)
	if err != nil {
		return err
	}
	defer root.Close()
	f, name, err := tempFile(root)
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), root.Remove(name))
}
