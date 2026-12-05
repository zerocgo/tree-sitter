package treesitter

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	DefaultLibName = "zerocgo_treesitter"
	DefaultEnvVar  = "ZEROCGO_TREESITTER_LIB"
)

// LoadOptions configures how the core tree-sitter shared library is located.
type LoadOptions struct {
	Path       string
	Name       string
	EnvVar     string
	SearchDirs []string
	Embedded   []byte
	CacheDir   string
}

// Option configures a LoadOptions value passed to Init or SetDefaultOptions.
type Option func(*LoadOptions)

// WithPath loads the shared library from an explicit file path.
func WithPath(path string) Option {
	return func(o *LoadOptions) { o.Path = path }
}

// WithSearchDirs appends directories searched for the shared library.
func WithSearchDirs(dirs ...string) Option {
	return func(o *LoadOptions) { o.SearchDirs = append(o.SearchDirs, dirs...) }
}

// WithEmbedded provides embedded shared library bytes (raw or gzip-compressed),
// extracted on demand to a SHA-256-keyed cache directory.
func WithEmbedded(data []byte) Option {
	return func(o *LoadOptions) { o.Embedded = data }
}

// WithCacheDir sets the directory used when extracting embedded libraries.
func WithCacheDir(dir string) Option {
	return func(o *LoadOptions) { o.CacheDir = dir }
}

var (
	defaultMu   sync.Mutex
	defaultOpts []Option
	defaultRT   atomic.Pointer[coreRuntime]

	loadedLibsMu sync.Mutex
	loadedLibs   = make(map[string]uintptr)
)

// SetDefaultOptions appends default load options (used by generated embed
// init() files or application startup configuration).
func SetDefaultOptions(opts ...Option) {
	defaultMu.Lock()
	defaultOpts = append(defaultOpts, opts...)
	defaultMu.Unlock()
}

// Init explicitly loads the core tree-sitter native library with the given
// options. Calling Init is optional; core APIs load lazily on first call.
func Init(opts ...Option) error {
	_, err := loadCore(opts...)
	return err
}

func loadCore(opts ...Option) (*coreRuntime, error) {
	if len(opts) == 0 {
		if rt := defaultRT.Load(); rt != nil {
			return rt, nil
		}
	}
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if rt := defaultRT.Load(); rt != nil {
		return rt, nil
	}

	cfg := LoadOptions{
		Name:   DefaultLibName,
		EnvVar: DefaultEnvVar,
	}
	for _, opt := range defaultOpts {
		if opt != nil {
			opt(&cfg)
		}
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	path, err := resolveCorePath(cfg)
	if err != nil {
		return nil, err
	}
	h, err := openOrReuseSharedLib(path)
	if err != nil {
		return nil, fmt.Errorf("treesitter: open %q: %w", path, err)
	}
	core, err := bindCoreRuntime(h, path, cfg.CacheDir)
	if err != nil {
		return nil, err
	}
	defaultRT.Store(core)
	return core, nil
}

func mustCore() *coreRuntime {
	if rt := defaultRT.Load(); rt != nil {
		return rt
	}
	rt, err := loadCore()
	if err != nil {
		panic(err)
	}
	return rt
}

func platformLibFilename(stem string) string {
	switch runtime.GOOS {
	case "darwin":
		return "lib" + stem + ".dylib"
	case "windows":
		return stem + ".dll"
	default:
		return "lib" + stem + ".so"
	}
}

func openOrReuseSharedLib(path string) (uintptr, error) {
	key := path
	if abs, err := filepath.Abs(path); err == nil {
		key = abs
	}
	if realPath, err := filepath.EvalSymlinks(key); err == nil {
		key = realPath
	}
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}

	loadedLibsMu.Lock()
	defer loadedLibsMu.Unlock()
	if h, ok := loadedLibs[key]; ok {
		return h, nil
	}
	h, err := openSharedLib(path)
	if err != nil {
		return 0, err
	}
	loadedLibs[key] = h
	return h, nil
}

func resolveCorePath(opts LoadOptions) (string, error) {
	if opts.Path != "" {
		return opts.Path, nil
	}
	if opts.EnvVar != "" {
		if v := os.Getenv(opts.EnvVar); v != "" {
			return v, nil
		}
	}
	filename := platformLibFilename(opts.Name)
	var tried []string
	check := func(candidate string) (string, bool) {
		tried = append(tried, candidate)
		info, err := os.Stat(candidate)
		return candidate, err == nil && !info.IsDir()
	}
	for _, dir := range opts.SearchDirs {
		if p, ok := check(filepath.Join(dir, filename)); ok {
			return p, nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		if p, ok := check(filepath.Join(exeDir, filename)); ok {
			return p, nil
		}
		if runtime.GOOS == "darwin" {
			if p, ok := check(filepath.Join(exeDir, "..", "Frameworks", filename)); ok {
				return p, nil
			}
		}
	}
	if len(opts.Embedded) > 0 {
		return extractEmbeddedLib(opts.Embedded, opts.CacheDir)
	}
	return "", fmt.Errorf("treesitter: library %q not found (tried: %s)", filename, strings.Join(tried, ", "))
}

func isGzipData(data []byte) bool {
	return len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b
}

func extractEmbeddedLib(data []byte, cacheDir string) (string, error) {
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	gzipped := isGzipData(data)

	baseDir := cacheDir
	if baseDir == "" {
		var err error
		baseDir, err = os.UserCacheDir()
		if err != nil {
			baseDir = os.TempDir()
		}
		baseDir = filepath.Join(baseDir, "zerocgo", "tree-sitter")
	}
	targetDir := filepath.Join(baseDir, hexSum[:16])
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("treesitter: create cache dir %q: %w", targetDir, err)
	}
	filename := platformLibFilename("lib")
	targetPath := filepath.Join(targetDir, filename)
	if info, err := os.Stat(targetPath); err == nil && !info.IsDir() && info.Size() > 0 {
		return targetPath, nil
	}

	tmp, err := os.CreateTemp(targetDir, filename+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("treesitter: create temp lib: %w", err)
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if gzipped {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("treesitter: decompress embedded lib: %w", err)
		}
		if _, err := io.Copy(tmp, gz); err != nil {
			_ = gz.Close()
			_ = tmp.Close()
			return "", fmt.Errorf("treesitter: decompress embedded lib: %w", err)
		}
		if err := gz.Close(); err != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("treesitter: decompress embedded lib: %w", err)
		}
	} else {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return "", fmt.Errorf("treesitter: write temp lib: %w", err)
		}
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("treesitter: chmod temp lib: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("treesitter: close temp lib: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		if info, statErr := os.Stat(targetPath); statErr == nil && !info.IsDir() && info.Size() > 0 {
			return targetPath, nil
		}
		return "", fmt.Errorf("treesitter: install cached lib: %w", err)
	}
	cleanupTmp = false
	return targetPath, nil
}
