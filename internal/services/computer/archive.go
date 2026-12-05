package computer

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func extractRelease(ctx context.Context, archive, destination, binary string) (string, error) {
	if err := os.Mkdir(destination, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(destination)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(archive, ".zip") {
		err = extractZip(ctx, archive, root)
	} else {
		err = extractTar(ctx, archive, root)
	}
	root.Close()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(destination, binary)); errors.Is(err, os.ErrNotExist) {
		entries, err := os.ReadDir(destination)
		if err != nil {
			return "", err
		}
		if len(entries) == 1 && entries[0].IsDir() {
			destination = filepath.Join(destination, entries[0].Name())
		}
	}
	if err := os.RemoveAll(filepath.Join(destination, "sdk")); err != nil {
		return "", err
	}
	root, err = os.OpenRoot(destination)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.Chmod(binary, 0755); err != nil {
		return "", fmt.Errorf("archive does not contain a usable %s: %w", binary, err)
	}
	return destination, nil
}

func archivePath(name string) (string, error) {
	clean := path.Clean(name)
	// Windows interprets backslashes and colons as path syntax, even in ZIPs.
	if strings.ContainsAny(name, "\\:") || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || !filepath.IsLocal(clean) {
		return "", fmt.Errorf("unsafe archive path %q", name)
	}
	return clean, nil
}

func extractZip(ctx context.Context, archive string, root *os.Root) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, entry := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name, err := archivePath(entry.Name)
		if err != nil {
			return err
		}
		mode := entry.Mode()
		if mode.IsDir() {
			if err := root.MkdirAll(name, 0755); err != nil {
				return err
			}
			continue
		}
		if !mode.IsRegular() {
			return fmt.Errorf("unsupported ZIP entry %q", name)
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		err = extractFile(ctx, root, name, mode, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTar(ctx context.Context, archive string, root *os.Root) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	r := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := archivePath(entry.Name)
		if err != nil {
			return err
		}
		switch entry.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0755)
		case tar.TypeReg, tar.TypeRegA:
			err = extractFile(ctx, root, name, entry.FileInfo().Mode(), r)
		case tar.TypeSymlink:
			target := entry.Linkname
			if path.IsAbs(target) || strings.ContainsAny(target, "\\:") {
				return fmt.Errorf("unsafe symlink target %q", target)
			}
			if _, err := archivePath(path.Join(path.Dir(name), target)); err != nil {
				return err
			}
			if err := root.MkdirAll(path.Dir(name), 0755); err != nil {
				return err
			}
			err = root.Symlink(target, name)
		default:
			return fmt.Errorf("unsupported tar entry %q", name)
		}
		if err != nil {
			return err
		}
	}
}

func extractFile(ctx context.Context, root *os.Root, name string, mode os.FileMode, r io.Reader) error {
	if err := root.MkdirAll(path.Dir(name), 0755); err != nil {
		return err
	}
	perm := os.FileMode(0644)
	if mode&0111 != 0 {
		perm = 0755
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, contextReader{ctx, r})
	return errors.Join(copyErr, f.Close())
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
