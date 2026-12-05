package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "tsgen: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printUsage()
		return fmt.Errorf("missing subcommand")
	}

	root, err := findRepoRoot()
	if err != nil {
		return err
	}
	grammars, err := loadGrammars(filepath.Join(root, "grammars.json"))
	if err != nil {
		return err
	}

	switch args[0] {
	case "sync":
		fs := flag.NewFlagSet("sync", flag.ContinueOnError)
		only := fs.String("only", "", "comma-separated subset of grammar packages to sync")
		cacheDir := fs.String("cache", envOr("GRAMMAR_SRC_CACHE", filepath.Join(root, "build", "src")), "source archive cache directory")
		jobs := fs.Int("jobs", runtime.NumCPU(), "number of concurrent workers")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		selected, _, err := filterSelection(grammars, *only, false)
		if err != nil {
			return err
		}
		return runSync(ctx, root, grammars, selected, *only == "", *cacheDir, *jobs)

	case "build":
		fs := flag.NewFlagSet("build", flag.ContinueOnError)
		outDir := fs.String("out", filepath.Join(root, "build"), "output directory for compiled libraries")
		stageDir := fs.String("stage", "", "optional release staging directory for gzipped libraries")
		cacheDir := fs.String("cache", envOr("GRAMMAR_SRC_CACHE", filepath.Join(root, "build", "src")), "source archive cache directory")
		targetOS := fs.String("os", envOr("TARGET_OS", runtime.GOOS), "target GOOS")
		targetArch := fs.String("arch", envOr("TARGET_ARCH", runtime.GOARCH), "target GOARCH")
		tsVersion := fs.String("ts-version", envOr("TREE_SITTER_VERSION", defaultTreeSitterVersion), "tree-sitter core git ref")
		only := fs.String("only", "", "comma-separated subset (core and/or grammar packages)")
		gzipOut := fs.Bool("gzip", false, "also write .gz files next to built libraries")
		force := fs.Bool("force", false, "rebuild outputs even if up to date")
		jobs := fs.Int("jobs", runtime.NumCPU(), "number of concurrent workers")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		target, err := lookupTarget(*targetOS, *targetArch)
		if err != nil {
			return err
		}
		selected, includeCore, err := filterSelection(grammars, *only, true)
		if err != nil {
			return err
		}
		return runBuild(ctx, buildConfig{
			root:        root,
			outDir:      *outDir,
			cacheDir:    *cacheDir,
			stageDir:    *stageDir,
			target:      target,
			tsVersion:   *tsVersion,
			gzipOutput:  *gzipOut,
			force:       *force,
			jobs:        *jobs,
			includeCore: includeCore,
			grammars:    selected,
		})

	case "embeds":
		fs := flag.NewFlagSet("embeds", flag.ContinueOnError)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return runEmbeds(root, grammars)

	case "check":
		fs := flag.NewFlagSet("check", flag.ContinueOnError)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return runCheck(root, grammars)

	case "-h", "--help", "help":
		printUsage()
		return nil

	default:
		printUsage()
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "grammars.json")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not locate grammars.json from working directory")
		}
		dir = parent
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage: go run ./internal/tsgen <command> [flags]

Commands:
  sync    Fetch highlights.scm and generate lang/*/lang.go and languages_test.go
  build   Compile native tree-sitter core and grammar shared libraries in parallel
  embeds  Generate platform embed_<os>_<arch>.go files for release tagging
  check   Verify grammars.json and generated Go files are in sync (offline)`)
}
