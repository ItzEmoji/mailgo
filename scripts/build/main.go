// Command build compiles mailgo. It is a Go program so that the same commands
// work in Bash, PowerShell and CI.
//
//	go run ./scripts/build          build for this machine into out/
//	go run ./scripts/build all      build all release targets into out/
//	go run ./scripts/build linux/arm64
//	go run ./scripts/build dist     build and pack the release archives into out/dist/
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	outDir     = "out"
	versionPkg = "github.com/itzemoji/mailgo/internal/version"
)

type target struct{ goos, goarch string }

var releaseTargets = []target{
	{"linux", "amd64"},
	{"linux", "arm64"},
	{"windows", "amd64"},
	{"windows", "arm64"},
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "build:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 0:
		host := target{runtime.GOOS, runtime.GOARCH}
		return compile(host, filepath.Join(outDir, "mailgo"+host.exe()))
	case len(args) == 1 && args[0] == "all":
		return compileAll()
	case len(args) == 1 && args[0] == "dist":
		return dist()
	}
	if len(args) == 1 {
		for _, t := range releaseTargets {
			if args[0] == t.goos+"/"+t.goarch {
				return compile(t, t.output())
			}
		}
	}
	return fmt.Errorf("unknown arguments %q, expected nothing, \"all\", \"dist\" or a target such as linux/arm64", args)
}

func (t target) exe() string {
	if t.goos == "windows" {
		return ".exe"
	}
	return ""
}

func (t target) output() string {
	return filepath.Join(outDir, fmt.Sprintf("mailgo_%s_%s%s", t.goos, t.goarch, t.exe()))
}

func compileAll() error {
	errs := make([]error, len(releaseTargets))
	var wg sync.WaitGroup
	for i, t := range releaseTargets {
		wg.Go(func() {
			errs[i] = compile(t, t.output())
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func compile(t target, output string) error {
	ldflags := fmt.Sprintf("-s -w -X %[1]s.Version=%[2]s -X %[1]s.Commit=%[3]s -X %[1]s.Date=%[4]s -X %[1]s.Build=%[5]s",
		versionPkg,
		buildVersion(),
		envOr("MAILGO_BUILD_COMMIT", gitOutput("unknown", "rev-parse", "--short", "HEAD")),
		envOr("MAILGO_BUILD_DATE", time.Now().UTC().Format(time.RFC3339)),
		envOr("MAILGO_BUILD_NUMBER", buildNumber()),
	)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", output, "./cmd/mailgo")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+t.goos, "GOARCH="+t.goarch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("compile %s/%s: %w", t.goos, t.goarch, err)
	}
	fmt.Println("built", output)
	return nil
}

// buildVersion is the version without "v". Between two releases it comes from the
// last tag, for example 1.2.0-5-gabc1234.
func buildVersion() string {
	return strings.TrimPrefix(envOr("MAILGO_BUILD_VERSION", gitOutput("dev", "describe", "--tags", "--dirty")), "v")
}

// buildNumber counts the commits, so it grows with every change and is the same
// on every computer. A shallow clone does not know all commits.
func buildNumber() string {
	if gitOutput("true", "rev-parse", "--is-shallow-repository") == "true" {
		return "unknown"
	}
	return gitOutput("unknown", "rev-list", "--count", "HEAD")
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func gitOutput(fallback string, args ...string) string {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return fallback
	}
	return strings.TrimSpace(string(out))
}
