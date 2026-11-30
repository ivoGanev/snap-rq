package openapisync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type fileSource struct{ path string }

func newFileSource(raw json.RawMessage, _ Secrets) (Source, error) {
	var s struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Path == "" {
		return nil, fmt.Errorf("a file source needs a path")
	}
	return &fileSource{path: s.Path}, nil
}

func (s *fileSource) Fetch(_ context.Context, prev Version) (Fetched, error) {
	return fetchFiles([]string{s.path}, prev)
}

// folderSource reads the spec files at the top level of a folder; subfolders
// are not searched.
type folderSource struct{ path string }

func newFolderSource(raw json.RawMessage, _ Secrets) (Source, error) {
	var s struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Path == "" {
		return nil, fmt.Errorf("a folder source needs a path")
	}
	return &folderSource{path: s.Path}, nil
}

func (s *folderSource) Fetch(_ context.Context, prev Version) (Fetched, error) {
	entries, err := os.ReadDir(s.path)
	if err != nil {
		return Fetched{}, err
	}
	var paths []string
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".yaml", ".yml", ".json":
			if !e.IsDir() {
				paths = append(paths, filepath.Join(s.path, e.Name()))
			}
		}
	}
	if len(paths) == 0 {
		return Fetched{}, fmt.Errorf("no .yaml, .yml or .json files in %s", s.path)
	}
	slices.Sort(paths)
	return fetchFiles(paths, prev)
}

// fetchFiles reads the files only when a name, size or time changed, and
// reports Unchanged when the bytes are the same anyway.
func fetchFiles(paths []string, prev Version) (Fetched, error) {
	var stamp strings.Builder
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return Fetched{}, err
		}
		if info.Size() > maxSpecBytes {
			return Fetched{}, fmt.Errorf("%s is larger than %d MB", p, maxSpecBytes>>20)
		}
		fmt.Fprintf(&stamp, "%s|%d|%d\n", filepath.Base(p), info.Size(), info.ModTime().UnixNano())
	}
	v := Version{Stamp: stamp.String()}
	if prev.Stamp == v.Stamp && prev.ContentHash != "" {
		v.ContentHash = prev.ContentHash
		return Fetched{Unchanged: true, Version: v}, nil
	}

	docs := make(map[string][]byte, len(paths))
	parts := make([][]byte, 0, 2*len(paths))
	for _, p := range paths {
		data, err := readLimited(p)
		if err != nil {
			return Fetched{}, err
		}
		name := filepath.Base(p)
		docs[name] = data
		parts = append(parts, []byte(name), data)
	}
	v.ContentHash = hashOf(parts...)
	if v.ContentHash == prev.ContentHash {
		return Fetched{Unchanged: true, Version: v}, nil
	}
	return Fetched{Docs: docs, Version: v}, nil
}

// readLimited guards against a file that grew past the limit after Stat.
func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSpecBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSpecBytes {
		return nil, fmt.Errorf("%s is larger than %d MB", path, maxSpecBytes>>20)
	}
	return data, nil
}
