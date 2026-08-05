package localfs

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"commissary/internal/application/port"
	"commissary/internal/domain/video"
)

type Store struct {
	root string
}

func New(root string) *Store { return &Store{root: root} }

var _ port.BlobStore = (*Store)(nil)

var errUnsafeKey = errors.New("localfs: unsafe storage key")

func cleanKey(key video.StorageKey) (string, error) {
	raw := strings.ReplaceAll(string(key), "\\", "/")
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", errUnsafeKey
		}
	}
	c := strings.TrimPrefix(path.Clean("/"+raw), "/")
	if c == "" || c == "." {
		return "", errUnsafeKey
	}
	return c, nil
}

func (s *Store) path(key video.StorageKey) (string, error) {
	c, err := cleanKey(key)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.root, filepath.FromSlash(c)), nil
}

func (s *Store) Put(ctx context.Context, key video.StorageKey, r io.Reader, size int64) (int64, error) {
	p, err := s.path(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n, err := io.Copy(f, r)
	if err != nil {
		return n, err
	}
	return n, f.Sync()
}

func (s *Store) Get(ctx context.Context, key video.StorageKey) (io.ReadCloser, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

func (s *Store) GetRange(ctx context.Context, key video.StorageKey, rng port.ByteRange) (io.ReadCloser, error) {
	p, err := s.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(rng.Start, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	length := rng.End - rng.Start + 1
	return &limitedFile{f: f, r: io.LimitReader(f, length)}, nil
}

func (s *Store) Size(ctx context.Context, key video.StorageKey) (int64, error) {
	p, err := s.path(key)
	if err != nil {
		return 0, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func (s *Store) Delete(ctx context.Context, key video.StorageKey) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Store) List(ctx context.Context, prefix video.StorageKey) ([]video.StorageKey, error) {
	c, err := cleanKey(prefix)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(s.root, filepath.FromSlash(c))
	info, err := os.Stat(base)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []video.StorageKey{video.StorageKey(c)}, nil
	}

	var keys []video.StorageKey
	err = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(s.root, p)
		if err != nil {
			return err
		}
		keys = append(keys, video.StorageKey(filepath.ToSlash(rel)))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return keys, nil
}

func (s *Store) DeletePrefix(ctx context.Context, prefix video.StorageKey) error {
	p, err := s.path(prefix)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

type limitedFile struct {
	f *os.File
	r io.Reader
}

func (l *limitedFile) Read(p []byte) (int, error) { return l.r.Read(p) }
func (l *limitedFile) Close() error               { return l.f.Close() }
