package config

import (
	"bytes"
	"io/fs"
	"slices"
	"strings"
	"time"
)

func Check(root string, files map[string]string) []Violation {
	src := make(mapFS, len(files))
	for p, content := range files {
		src[p] = []byte(content)
	}
	_, vs := load(src, root, false)
	return vs
}

type mapFS map[string][]byte

func (m mapFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	b, ok := m[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &mapFile{name: name, Reader: bytes.NewReader(b)}, nil
}

func (m mapFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	prefix := name + "/"
	if name == "." {
		prefix = ""
	}
	seen := map[string]fs.DirEntry{}
	for p, content := range m {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || rest == "" {
			continue
		}
		if head, _, hasSlash := strings.Cut(rest, "/"); hasSlash {
			if _, exists := seen[head]; !exists {
				seen[head] = mapDirEntry{name: head, dir: true}
			}
			continue
		}
		seen[rest] = mapDirEntry{name: rest, size: int64(len(content))}
	}
	if len(seen) == 0 {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	names := make([]string, 0, len(seen))
	for k := range seen {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]fs.DirEntry, len(names))
	for i, k := range names {
		out[i] = seen[k]
	}
	return out, nil
}

type mapDirEntry struct {
	name string
	size int64
	dir  bool
}

func (d mapDirEntry) Name() string { return d.name }
func (d mapDirEntry) IsDir() bool  { return d.dir }
func (d mapDirEntry) Type() fs.FileMode {
	if d.dir {
		return fs.ModeDir
	}
	return 0
}
func (d mapDirEntry) Info() (fs.FileInfo, error) {
	return mapInfo{name: d.name, size: d.size, dir: d.dir}, nil
}

type mapFile struct {
	name string
	*bytes.Reader
}

func (f *mapFile) Stat() (fs.FileInfo, error) {
	return mapInfo{name: f.name, size: f.Size()}, nil
}

func (f *mapFile) Close() error { return nil }

type mapInfo struct {
	name string
	size int64
	dir  bool
}

func (i mapInfo) Name() string { return i.name }
func (i mapInfo) Size() int64  { return i.size }
func (i mapInfo) Mode() fs.FileMode {
	if i.dir {
		return fs.ModeDir | 0o555
	}
	return 0o444
}
func (i mapInfo) ModTime() time.Time { return time.Time{} }
func (i mapInfo) IsDir() bool        { return i.dir }
func (i mapInfo) Sys() any           { return nil }
