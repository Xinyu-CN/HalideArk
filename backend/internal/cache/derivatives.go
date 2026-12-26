package cache

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

var safeAssetID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// Derivative names stored per asset.
const (
	DerivativeThumb   = "thumb"
	DerivativePreview = "preview"
	DerivativePoster  = "poster"
)

// ErrDerivativeMissing is returned when a derivative file does not exist.
var ErrDerivativeMissing = errors.New("derivative not found")

// DerivativeStore keeps generated thumbnails, previews, and video posters on local disk,
// one directory per asset.
type DerivativeStore struct {
	root string
}

// NewDerivativeStore creates the root directory.
func NewDerivativeStore(root string) (*DerivativeStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create derivative dir: %w", err)
	}
	return &DerivativeStore{root: root}, nil
}

func (s *DerivativeStore) path(assetID, name string) (string, error) {
	if !safeAssetID.MatchString(assetID) {
		return "", errors.New("invalid asset id")
	}
	switch name {
	case DerivativeThumb, DerivativePreview, DerivativePoster:
	default:
		return "", errors.New("invalid derivative name")
	}
	return filepath.Join(s.root, assetID, name+".img"), nil
}

// Put writes a derivative atomically.
func (s *DerivativeStore) Put(assetID, name string, data []byte) error {
	p, err := s.path(assetID, name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// Open returns the derivative file.
func (s *DerivativeStore) Open(assetID, name string) (*os.File, os.FileInfo, error) {
	p, err := s.path(assetID, name)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, ErrDerivativeMissing
		}
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// Read returns derivative bytes.
func (s *DerivativeStore) Read(assetID, name string) ([]byte, error) {
	p, err := s.path(assetID, name)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, ErrDerivativeMissing
	}
	return data, err
}

// Exists reports whether a derivative is present.
func (s *DerivativeStore) Exists(assetID, name string) bool {
	p, err := s.path(assetID, name)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// DeleteAsset removes every derivative of an asset.
func (s *DerivativeStore) DeleteAsset(assetID string) error {
	if !safeAssetID.MatchString(assetID) {
		return errors.New("invalid asset id")
	}
	return os.RemoveAll(filepath.Join(s.root, assetID))
}
