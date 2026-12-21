package sysfake

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Paths are cleaned lexically, as Ruby's File.expand_path does: "a/../b" is
// "b" even when a is a symlink.

const maxLinks = 40

var (
	errLoop     = errors.New("too many levels of symbolic links")
	errIsDir    = errors.New("is a directory")
	errNotDir   = errors.New("not a directory")
	errNotALink = errors.New("invalid argument: not a symlink")
)

type kind int

const (
	kindMissing kind = iota
	kindFile
	kindDir
	kindLink
)

func (f *Fake) abs(path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(f.Cwd, path)
	}
	return filepath.Clean(path)
}

func (f *Fake) kindOf(path string) kind {
	if _, ok := f.Links[path]; ok {
		return kindLink
	}
	if _, ok := f.Files[path]; ok {
		return kindFile
	}
	if path == "/" || f.Dirs[path] {
		return kindDir
	}
	prefix := path + "/"
	for _, keys := range [][]string{keysOf(f.Files), keysOf(f.Links), keysOf(f.Dirs)} {
		for _, key := range keys {
			if strings.HasPrefix(key, prefix) {
				return kindDir
			}
		}
	}
	return kindMissing
}

func keysOf[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

// resolve follows the symlinks in every component of path, and in the last
// one too when followLast is set.
func (f *Fake) resolve(path string, followLast bool) (string, error) {
	path = f.abs(path)
	for hops := 0; ; hops++ {
		if hops > maxLinks {
			return "", errLoop
		}
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		current := "/"
		replaced := false
		for i, part := range parts {
			if part == "" {
				continue
			}
			next := filepath.Join(current, part)
			target, isLink := f.Links[next]
			if !isLink || (i == len(parts)-1 && !followLast) {
				current = next
				continue
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(current, target)
			}
			path = filepath.Clean(filepath.Join(append([]string{target}, parts[i+1:]...)...))
			replaced = true
			break
		}
		if !replaced {
			return current, nil
		}
	}
}

type info struct {
	name string
	size int64
	mode fs.FileMode
	mod  time.Time
}

func (i info) Name() string       { return i.name }
func (i info) Size() int64        { return i.size }
func (i info) Mode() fs.FileMode  { return i.mode }
func (i info) ModTime() time.Time { return i.mod }
func (i info) IsDir() bool        { return i.mode.IsDir() }
func (i info) Sys() any           { return nil }

func (f *Fake) infoOf(name, path string) (fs.FileInfo, bool) {
	switch f.kindOf(path) {
	case kindFile:
		return info{name: name, size: int64(len(f.Files[path])), mode: 0o644, mod: f.Clock}, true
	case kindDir:
		return info{name: name, mode: fs.ModeDir | 0o755, mod: f.Clock}, true
	case kindLink:
		return info{name: name, size: int64(len(f.Links[path])), mode: fs.ModeSymlink | 0o777, mod: f.Clock}, true
	}
	return nil, false
}

func pathError(op, path string, err error) error {
	return &fs.PathError{Op: op, Path: path, Err: err}
}

// ReadFileHead is ReadFile's first n bytes, recorded as its own call.
func (f *Fake) ReadFileHead(path string, n int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ReadFileHead", path)
	return f.read(path, n)
}

func (f *Fake) ReadFile(path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ReadFile", path)
	return f.read(path, -1)
}

// read copies at most n bytes of the file at path (all of it when n < 0).
func (f *Fake) read(path string, n int64) ([]byte, error) {
	resolved, err := f.resolve(path, true)
	if err != nil {
		return nil, pathError("open", path, err)
	}
	switch f.kindOf(resolved) {
	case kindFile:
		data := f.Files[resolved]
		if n >= 0 && int64(len(data)) > n {
			data = data[:n]
		}
		return append([]byte(nil), data...), nil
	case kindDir:
		return nil, pathError("read", path, errIsDir)
	}
	return nil, pathError("open", path, fs.ErrNotExist)
}

// WriteFile stores data; the parent directory must exist.
func (f *Fake) WriteFile(path string, data []byte, _ fs.FileMode) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("WriteFile", path)
	resolved, err := f.resolve(path, true)
	if err != nil {
		return pathError("open", path, err)
	}
	if f.kindOf(filepath.Dir(resolved)) != kindDir {
		return pathError("open", path, fs.ErrNotExist)
	}
	if f.kindOf(resolved) == kindDir {
		return pathError("open", path, errIsDir)
	}
	f.Files[resolved] = append([]byte(nil), data...)
	return nil
}

func (f *Fake) Lstat(path string) (fs.FileInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Lstat", path)
	resolved, err := f.resolve(path, false)
	if err != nil {
		return nil, pathError("lstat", path, err)
	}
	if fi, ok := f.infoOf(filepath.Base(f.abs(path)), resolved); ok {
		return fi, nil
	}
	return nil, pathError("lstat", path, fs.ErrNotExist)
}

func (f *Fake) Stat(path string) (fs.FileInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Stat", path)
	resolved, err := f.resolve(path, true)
	if err != nil {
		return nil, pathError("stat", path, err)
	}
	if fi, ok := f.infoOf(filepath.Base(f.abs(path)), resolved); ok {
		return fi, nil
	}
	return nil, pathError("stat", path, fs.ErrNotExist)
}

// Writable is true for a path that exists and is not marked ReadOnly.
func (f *Fake) Writable(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Writable", path)
	resolved, err := f.resolve(path, true)
	if err != nil || f.kindOf(resolved) == kindMissing {
		return false
	}
	return !f.ReadOnly[resolved]
}

func (f *Fake) Readlink(path string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Readlink", path)
	resolved, err := f.resolve(path, false)
	if err != nil {
		return "", pathError("readlink", path, err)
	}
	if target, ok := f.Links[resolved]; ok {
		return target, nil
	}
	if f.kindOf(resolved) == kindMissing {
		return "", pathError("readlink", path, fs.ErrNotExist)
	}
	return "", pathError("readlink", path, errNotALink)
}

func (f *Fake) Realpath(path string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Realpath", path)
	resolved, err := f.resolve(path, true)
	if err != nil {
		return "", pathError("realpath", path, err)
	}
	if f.kindOf(resolved) == kindMissing {
		return "", pathError("realpath", path, fs.ErrNotExist)
	}
	return resolved, nil
}

// all is every path the fake knows, implicit directories included.
func (f *Fake) all() []string {
	seen := map[string]bool{"/": true}
	for _, keys := range [][]string{keysOf(f.Files), keysOf(f.Links), keysOf(f.Dirs)} {
		for _, key := range keys {
			for p := key; p != "/" && !seen[p]; p = filepath.Dir(p) {
				seen[p] = true
			}
		}
	}
	return keysOf(seen)
}

func (f *Fake) ReadDir(path string) ([]fs.DirEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ReadDir", path)
	resolved, err := f.resolve(path, true)
	if err != nil {
		return nil, pathError("open", path, err)
	}
	switch f.kindOf(resolved) {
	case kindMissing:
		return nil, pathError("open", path, fs.ErrNotExist)
	case kindFile:
		return nil, pathError("readdirent", path, errNotDir)
	}
	var entries []fs.DirEntry
	for _, p := range f.all() {
		if p != "/" && filepath.Dir(p) == resolved {
			fi, _ := f.infoOf(filepath.Base(p), p)
			entries = append(entries, fs.FileInfoToDirEntry(fi))
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

// Glob matches filepath.Match patterns against every known path, sorted. A
// relative pattern matches below Cwd and returns relative paths.
func (f *Fake) Glob(pattern string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Glob", pattern)
	if _, err := filepath.Match(pattern, ""); err != nil {
		return nil, err
	}
	absolute := f.abs(pattern)
	var matches []string
	for _, p := range f.all() {
		if ok, _ := filepath.Match(absolute, p); !ok {
			continue
		}
		if !filepath.IsAbs(pattern) {
			p, _ = filepath.Rel(f.Cwd, p)
		}
		matches = append(matches, p)
	}
	sort.Strings(matches)
	return matches, nil
}

// MkdirTemp makes an empty directory in dir ("" is /tmp; symlinks are
// followed), named by pattern with its last "*" (or its end) replaced by a
// counter that skips every name already taken.
func (f *Fake) MkdirTemp(dir, pattern string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("MkdirTemp", dir, pattern)
	parent := "/tmp"
	if dir != "" {
		resolved, err := f.resolve(dir, true)
		if err != nil {
			return "", pathError("mkdirtemp", dir, err)
		}
		if f.kindOf(resolved) != kindDir {
			return "", pathError("mkdirtemp", dir, fs.ErrNotExist)
		}
		parent = resolved
	}
	for {
		f.temps++
		n := fmt.Sprint(f.temps)
		name := pattern + n
		if i := strings.LastIndex(pattern, "*"); i >= 0 {
			name = pattern[:i] + n + pattern[i+1:]
		}
		path := filepath.Join(parent, name)
		if f.kindOf(path) == kindMissing {
			f.Dirs[path] = true
			return path, nil
		}
	}
}

// RemoveAll removes path and everything under it; a missing path is fine.
func (f *Fake) RemoveAll(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("RemoveAll", path)
	path = f.abs(path)
	under := func(key string) bool { return key == path || strings.HasPrefix(key, path+"/") }
	for key := range f.Files {
		if under(key) {
			delete(f.Files, key)
		}
	}
	for key := range f.Links {
		if under(key) {
			delete(f.Links, key)
		}
	}
	for key := range f.Dirs {
		if under(key) {
			delete(f.Dirs, key)
		}
	}
	return nil
}
