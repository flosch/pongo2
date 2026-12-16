package pongo2

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

// FSLoader supports the fs.FS interface for loading templates
type FSLoader struct {
	fs fs.FS
}

// NewFSLoader creates a new template loader that reads templates from an fs.FS
// filesystem. This is useful for loading templates from embedded filesystems
// (using Go's embed package) or any other fs.FS implementation.
func NewFSLoader(fs fs.FS) *FSLoader {
	return &FSLoader{
		fs: fs,
	}
}

// Abs resolves name relative to the directory of base as a slash-separated fs.FS path.
func (l *FSLoader) Abs(base, name string) string {
	// fs.FS paths are always slash-separated, so path/filepath must not be used here.
	// If base came from another loader (such as an OS absolute path from LocalFilesystemLoader),
	// it is not a valid fs.FS path; resolve name relative to the root instead.
	if base != "" && !fs.ValidPath(base) {
		return path.Clean(strings.TrimLeft(name, "/"))
	}
	return path.Join(path.Dir(base), name)
}

// Get opens the named template from the underlying fs.FS.
func (l *FSLoader) Get(name string) (io.Reader, error) {
	f, err := l.fs.Open(name)
	if err != nil {
		return nil, fmt.Errorf("load template: %w", err)
	}
	if info, statErr := f.Stat(); statErr == nil && info.IsDir() {
		_ = f.Close()
		return nil, fmt.Errorf("load template: %w", &fs.PathError{Op: "open", Path: name, Err: errors.New("is a directory")})
	}
	return f, nil
}

// LocalFilesystemLoader represents a local filesystem loader with basic
// BaseDirectory capabilities. The access to the local filesystem is unrestricted.
type LocalFilesystemLoader struct {
	mu      sync.RWMutex
	baseDir string
}

// MustNewLocalFileSystemLoader creates a new LocalFilesystemLoader instance
// and panics if there's any error during instantiation. The parameters
// are the same like NewLocalFileSystemLoader.
func MustNewLocalFileSystemLoader(baseDir string) *LocalFilesystemLoader {
	fs, err := NewLocalFileSystemLoader(baseDir)
	if err != nil {
		log.Panic(err)
	}
	return fs
}

// NewLocalFileSystemLoader creates a new LocalFilesystemLoader and allows
// templatesto be loaded from disk (unrestricted). If any base directory
// is given (or being set using SetBaseDir), this base directory is being used
// for path calculation in template inclusions/imports. Otherwise the path
// is calculated based relatively to the including template's path.
func NewLocalFileSystemLoader(baseDir string) (*LocalFilesystemLoader, error) {
	fs := &LocalFilesystemLoader{}
	if baseDir != "" {
		if err := fs.SetBaseDir(baseDir); err != nil {
			return nil, err
		}
	}
	return fs, nil
}

// SetBaseDir sets the template's base directory. This directory will
// be used for any relative path in filters, tags and From*-functions to determine
// your template. See the comment for NewLocalFileSystemLoader as well.
func (fs *LocalFilesystemLoader) SetBaseDir(path string) error {
	// Make the path absolute
	if !filepath.IsAbs(path) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("resolve base directory: %w", err)
		}
		path = abs
	}

	// Check for existence
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("check base directory: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("the given path '%s' is not a directory", path)
	}

	fs.mu.Lock()
	fs.baseDir = path
	fs.mu.Unlock()
	return nil
}

// Get reads the path's content from your local filesystem.
func (fs *LocalFilesystemLoader) Get(path string) (io.Reader, error) {
	buf, err := os.ReadFile(path) //nolint:gosec // G304: this loader reads arbitrary local paths by design (see type doc)
	if err != nil {
		return nil, fmt.Errorf("load template: %w", err)
	}
	return bytes.NewReader(buf), nil
}

// Abs resolves a filename relative to the base directory. Absolute paths are allowed.
// When there's no base dir set, the absolute path to the filename
// will be calculated based on either the provided base directory (which
// might be a path of a template which includes another template) or
// the current working directory.
func (fs *LocalFilesystemLoader) Abs(base, name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}

	fs.mu.RLock()
	baseDir := fs.baseDir
	fs.mu.RUnlock()

	// Our own base dir has always priority; if there's none
	// we use the path provided in base.
	var err error
	if baseDir == "" {
		if base == "" {
			base, err = os.Getwd()
			if err != nil {
				panic(err)
			}
			return filepath.Join(base, name)
		}

		return filepath.Join(filepath.Dir(base), name)
	}

	return filepath.Join(baseDir, name)
}
