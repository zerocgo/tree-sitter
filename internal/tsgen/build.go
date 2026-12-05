package main

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type buildConfig struct {
	root        string
	outDir      string
	cacheDir    string
	stageDir    string
	target      Target
	tsVersion   string
	gzipOutput  bool
	force       bool
	jobs        int
	includeCore bool
	grammars    []Grammar
}

func runBuild(ctx context.Context, cfg buildConfig) error {
	grammarOutDir := filepath.Join(cfg.outDir, "grammars")
	if err := os.MkdirAll(grammarOutDir, 0o755); err != nil {
		return err
	}

	cache := newRepoCache(cfg.cacheDir)

	if cfg.includeCore {
		if err := buildCore(ctx, cfg, cache); err != nil {
			return err
		}
	}

	return runParallel(ctx, cfg.grammars, cfg.jobs, func(ctx context.Context, g Grammar) error {
		return buildGrammar(ctx, cfg, cache, grammarOutDir, g)
	})
}

func buildCore(ctx context.Context, cfg buildConfig, cache *RepoCache) error {
	tsRoot, err := cache.Fetch(ctx, "tree-sitter/tree-sitter", cfg.tsVersion)
	if err != nil {
		return fmt.Errorf("fetch tree-sitter %s: %w", cfg.tsVersion, err)
	}

	libC := filepath.Join(tsRoot, "lib", "src", "lib.c")
	shimC := filepath.Join(cfg.root, "native", "shim.c")
	outFile := filepath.Join(cfg.outDir, cfg.target.CoreFile)

	if cfg.force || needsRebuild(outFile, libC, shimC) {
		args := []string{
			"-I" + filepath.Join(tsRoot, "lib", "include"),
			"-I" + filepath.Join(tsRoot, "lib", "src"),
		}
		if cfg.target.OS == "windows" {
			args = append(args,
				"-Wl,/DEF:"+filepath.Join(tsRoot, "lib", "src", "tree_sitter.def"),
				"-Wl,/EXPORT:zts_free",
				"-Wl,/EXPORT:zts_query_captures_into",
			)
		}
		args = append(args, libC, shimC)

		fmt.Printf("[core] building %s (tree-sitter %s)\n", cfg.target.CoreFile, cfg.tsVersion)
		if err := compileShared(ctx, cfg.target, outFile, args); err != nil {
			return fmt.Errorf("build core: %w", err)
		}
	}

	if cfg.gzipOutput {
		if err := gzipFile(outFile, outFile+".gz", cfg.force); err != nil {
			return err
		}
	}
	if cfg.stageDir != "" {
		dest := filepath.Join(cfg.stageDir, "libs", cfg.target.OS+"_"+cfg.target.Arch, cfg.target.CoreFile+".gz")
		if err := gzipFile(outFile, dest, cfg.force); err != nil {
			return err
		}
	}
	return nil
}

func buildGrammar(ctx context.Context, cfg buildConfig, cache *RepoCache, grammarOutDir string, g Grammar) error {
	srcRoot, err := cache.Fetch(ctx, g.Repo, g.Ref)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", g.Pkg, err)
	}

	srcDir := filepath.Join(srcRoot, filepath.FromSlash(g.Subdir), "src")
	inputs := []string{filepath.Join(srcDir, "parser.c")}
	scannerC := filepath.Join(srcDir, "scanner.c")
	if _, err := os.Stat(scannerC); err == nil {
		inputs = append(inputs, scannerC)
	}

	outFile := filepath.Join(grammarOutDir, g.Symbol+"."+cfg.target.Ext)
	if cfg.force || needsRebuild(outFile, inputs...) {
		args := []string{"-I" + srcDir}
		if cfg.target.OS == "windows" {
			args = append(args, "-Wl,/EXPORT:"+g.Symbol)
		}
		args = append(args, inputs...)

		fmt.Printf("[%s] building %s.%s\n", g.Pkg, g.Symbol, cfg.target.Ext)
		if err := compileShared(ctx, cfg.target, outFile, args); err != nil {
			return fmt.Errorf("build %s: %w", g.Pkg, err)
		}
	}

	if cfg.gzipOutput {
		if err := gzipFile(outFile, outFile+".gz", cfg.force); err != nil {
			return err
		}
	}
	if cfg.stageDir != "" {
		dest := filepath.Join(cfg.stageDir, "lang", g.Pkg, "libs", cfg.target.OS+"_"+cfg.target.Arch, g.Symbol+"."+cfg.target.Ext+".gz")
		if err := gzipFile(outFile, dest, cfg.force); err != nil {
			return err
		}
	}
	return nil
}

func compileShared(ctx context.Context, t Target, outFile string, extraArgs []string) error {
	var (
		cc   string
		args []string
	)
	switch t.OS {
	case "windows":
		cc = envOr("CC", "clang")
		triple := "x86_64-pc-windows-msvc"
		if t.Arch == "arm64" {
			triple = "aarch64-pc-windows-msvc"
		}
		args = append(args, "--target="+triple, "-O3", "-shared")
	case "darwin":
		cc = envOr("CC", "cc")
		archFlag := "x86_64"
		if t.Arch == "arm64" {
			archFlag = "arm64"
		}
		args = append(args, "-arch", archFlag, "-O3", "-fPIC", "-dynamiclib")
	default:
		cc = envOr("CC", "cc")
		args = append(args, "-O3", "-fPIC", "-shared")
	}

	args = append(args, extraArgs...)
	args = append(args, "-o", outFile)

	cmd := exec.CommandContext(ctx, cc, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed: %w\n%s", cc, err, string(out))
	}

	switch t.OS {
	case "darwin":
		if stripPath, err := exec.LookPath("strip"); err == nil {
			if out, err := exec.CommandContext(ctx, stripPath, "-x", outFile).CombinedOutput(); err != nil {
				return fmt.Errorf("strip -x %s: %w\n%s", outFile, err, string(out))
			}
		}
	case "linux":
		if stripPath, err := exec.LookPath("strip"); err == nil {
			if out, err := exec.CommandContext(ctx, stripPath, "--strip-unneeded", outFile).CombinedOutput(); err != nil {
				return fmt.Errorf("strip %s: %w\n%s", outFile, err, string(out))
			}
		}
	}
	return nil
}

func needsRebuild(outFile string, inputs ...string) bool {
	outInfo, err := os.Stat(outFile)
	if err != nil {
		return true
	}
	outMod := outInfo.ModTime()
	for _, in := range inputs {
		inInfo, err := os.Stat(in)
		if err != nil || inInfo.ModTime().After(outMod) {
			return true
		}
	}
	return false
}

func gzipFile(src, dst string, force bool) error {
	if !force && !needsRebuild(dst, src) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	gw, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		_ = out.Close()
		return err
	}
	gw.ModTime = time.Time{}

	_, copyErr := io.Copy(gw, in)
	gwErr := gw.Close()
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if gwErr != nil {
		return gwErr
	}
	return closeErr
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
