package storage

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
)

var (
	objectKey  = regexp.MustCompile(`^[0-9a-f]{32}/[0-9a-f]{32}$`)
	projectKey = regexp.MustCompile(`^[0-9a-f]{32}$`)
	errKey     = errors.New("invalid object key")
)

// Local stores private immutable files on one mounted filesystem.
type Local struct {
	directory string
}

func NewLocal(directory string) *Local {
	return &Local{directory: directory}
}

func (s *Local) Put(ctx context.Context, key string, source io.Reader) error {
	if !objectKey.MatchString(key) {
		return errKey
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	directory := path.Dir(key)
	if err := root.Mkdir(directory, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	temporary := key + ".part"
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temporary) }()

	_, err = io.Copy(file, contextReader{ctx: ctx, reader: source})
	if err != nil {
		_ = file.Close()
		return err
	}
	if err := errors.Join(ctx.Err(), file.Sync(), file.Close()); err != nil {
		return err
	}
	// A hard link publishes atomically with no possibility of replacing an existing object.
	if err := root.Link(temporary, key); err != nil {
		return err
	}
	if err := errors.Join(root.Remove(temporary), syncDirectory(root, directory), syncDirectory(root, ".")); err != nil {
		_ = root.Remove(key)
		return err
	}
	return nil
}

func syncDirectory(root *os.Root, name string) error {
	directory, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (s *Local) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	if !objectKey.MatchString(key) {
		return nil, 0, errKey
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(key)
	if err != nil {
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		return nil, 0, errors.New("object is not a regular file")
	}
	file, err := root.Open(key)
	if err != nil {
		return nil, 0, err
	}
	// Use the open descriptor for the size, binding it to the stream.
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, 0, errors.New("could not open a regular object")
	}
	return file, info.Size(), nil
}

func (s *Local) Delete(ctx context.Context, key string) error {
	if !objectKey.MatchString(key) {
		return errKey
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(key); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return syncDirectory(root, path.Dir(key))
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
