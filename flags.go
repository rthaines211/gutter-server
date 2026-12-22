package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// stringList is a flag.Value that collects every occurrence of a repeated flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ", ") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// launchDirs returns the library folders the launching app passed: the
// bookmarked ones, opened with open, then the offline ones, which are never
// opened. A folder passed both ways is offline.
func launchDirs(bookmarks, offline []string, open func(string) (string, error)) (dirs, off []string, err error) {
	for _, o := range offline {
		if !filepath.IsAbs(o) {
			return nil, nil, fmt.Errorf("-offline %q is not an absolute path", o)
		}
		if o = filepath.Clean(o); !slices.Contains(off, o) {
			off = append(off, o)
		}
	}
	for _, b := range bookmarks {
		dir, err := open(b)
		if err != nil {
			return nil, nil, fmt.Errorf("cannot resolve %s: %w", b, err)
		}
		if !slices.Contains(off, filepath.Clean(dir)) {
			dirs = append(dirs, dir)
		}
	}
	return append(dirs, off...), off, nil
}
