package server

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// maxEntries is how many files, folders and links a repository may have.
const maxEntries = 100000

// unpackTarball writes a GitHub tarball into dir, without the one top folder
// GitHub puts everything in. os.Root rejects entries that would leave dir, and
// a symlink may only point inside it: it must not sit behind another link, and
// once everything is written each link has to resolve inside dir or be
// dangling. The files may add up to limit bytes, and there may be at most
// maxEntries entries. A failed unpack can leave files in dir, which the caller
// removes.
func unpackTarball(r io.Reader, dir string, limit int64) error {
	return unpack(r, dir, limit, maxEntries)
}

func unpack(r io.Reader, dir string, limit int64, entries int) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("read the download: %w", err)
	}
	defer func() { _ = gz.Close() }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	tr := tar.NewReader(gz)
	left := limit
	var links []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return checkLinks(root, links)
		}
		if err != nil {
			return fmt.Errorf("read the download: %w", err)
		}
		if path.IsAbs(h.Name) {
			return fmt.Errorf("%s leaves the repository", h.Name)
		}
		_, rel, _ := strings.Cut(h.Name, "/")
		if strings.Trim(rel, "/") == "" {
			continue // the top folder itself, or the pax header, which has no folder
		}
		p := path.Clean(rel)
		if p == ".." || strings.HasPrefix(p, "../") {
			return fmt.Errorf("%s leaves the repository", h.Name)
		}
		if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeSymlink {
			if entries--; entries < 0 {
				return fmt.Errorf("the repository has more than %d files and folders", maxEntries)
			}
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(p, 0o750)
		case tar.TypeReg:
			if h.Size > left {
				return fmt.Errorf("the repository is larger than %d MiB", limit>>20)
			}
			left -= h.Size
			err = writeEntry(root, p, h.Mode, tr)
		case tar.TypeSymlink:
			if err = linkEntry(root, p, h.Linkname); err == nil {
				links = append(links, p)
			}
		default:
			continue // hard links, devices and headers aren't part of a project
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
}

// writeEntry writes one file of the tarball. An executable file, such as a
// gradlew script, stays executable.
func writeEntry(root *os.Root, p string, mode int64, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(p), 0o750); err != nil {
		return err
	}
	perm := os.FileMode(0o640)
	if mode&0o111 != 0 {
		perm = 0o750
	}
	f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// linkEntry makes one symlink of the tarball, when it points inside the
// repository.
func linkEntry(root *os.Root, p, target string) error {
	to := path.Join(path.Dir(p), target)
	if path.IsAbs(target) || to == ".." || strings.HasPrefix(to, "../") {
		return fmt.Errorf("the link to %s leaves the repository", target)
	}
	if err := root.MkdirAll(path.Dir(p), 0o750); err != nil {
		return err
	}
	// A link behind another link would make the lexical check above wrong.
	parts := strings.Split(path.Dir(p), "/")
	for i := range parts {
		dir := strings.Join(parts[:i+1], "/")
		if fi, err := root.Lstat(dir); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("the link is inside the link %s", dir)
		}
	}
	return root.Symlink(target, p)
}

// checkLinks makes sure every link resolves inside the repository, now that
// all entries are written: a later entry can change where an earlier link
// goes. A link that points at nothing is fine. A link that escapes is removed
// and refused.
func checkLinks(root *os.Root, links []string) error {
	for _, p := range links {
		if _, err := root.Stat(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_ = root.Remove(p)
			return fmt.Errorf("%s: the link leaves the repository: %w", p, err)
		}
	}
	return nil
}
