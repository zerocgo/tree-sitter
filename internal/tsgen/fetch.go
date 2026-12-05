package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type fetchCall struct {
	done chan struct{}
	dir  string
	err  error
}

// RepoCache downloads and caches GitHub repository archives without racing
// across concurrent workers that share the same upstream repository.
type RepoCache struct {
	dir    string
	client *http.Client

	mu       sync.Mutex
	inflight map[string]*fetchCall
}

func newRepoCache(dir string) *RepoCache {
	return &RepoCache{
		dir: dir,
		client: &http.Client{
			Timeout: 5 * time.Minute,
		},
		inflight: make(map[string]*fetchCall),
	}
}

func (c *RepoCache) Fetch(ctx context.Context, repo, ref string) (string, error) {
	slug := strings.ReplaceAll(repo, "/", "_") + "_" + ref
	dest := filepath.Join(c.dir, slug)

	if info, err := os.Stat(dest); err == nil && info.IsDir() {
		return dest, nil
	}

	c.mu.Lock()
	if call, ok := c.inflight[slug]; ok {
		c.mu.Unlock()
		<-call.done
		return call.dir, call.err
	}
	call := &fetchCall{done: make(chan struct{})}
	c.inflight[slug] = call
	c.mu.Unlock()

	call.dir, call.err = c.fetchOnce(ctx, repo, ref, dest)
	close(call.done)

	c.mu.Lock()
	delete(c.inflight, slug)
	c.mu.Unlock()

	return call.dir, call.err
}

func (c *RepoCache) fetchOnce(ctx context.Context, repo, ref, dest string) (string, error) {
	if info, err := os.Stat(dest); err == nil && info.IsDir() {
		return dest, nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return "", fmt.Errorf("mkdir cache %s: %w", c.dir, err)
	}

	// GitHub's /archive/<ref>.tar.gz resolves tags, branches, and commit SHAs.
	url := fmt.Sprintf("https://github.com/%s/archive/%s.tar.gz", repo, ref)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "zerocgo-tree-sitter-tsgen")

	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: unexpected HTTP %s", url, resp.Status)
	}

	tmpDir, err := os.MkdirTemp(c.dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("mktemp in %s: %w", c.dir, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	if err := extractTarGz(resp.Body, tmpDir); err != nil {
		return "", fmt.Errorf("extract %s: %w", url, err)
	}

	if err := os.Rename(tmpDir, dest); err != nil {
		// Another process may have populated dest concurrently.
		if info, statErr := os.Stat(dest); statErr == nil && info.IsDir() {
			return dest, nil
		}
		return "", fmt.Errorf("commit cache %s: %w", dest, err)
	}
	cleanup = false
	return dest, nil
}

func extractTarGz(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}

		// Strip top-level archive directory component.
		_, rel, ok := strings.Cut(hdr.Name, "/")
		if !ok || rel == "" {
			continue
		}

		target := filepath.Join(dest, filepath.FromSlash(rel))
		if !isWithinDir(dest, target) {
			return fmt.Errorf("illegal archive entry %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o755|0o644)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, tr)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
}

func isWithinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
