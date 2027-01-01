package main

import (
	"archive/tar"
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

var distDir = filepath.Join(outDir, "dist")

// extraFiles are in every archive next to the binary.
var extraFiles = []string{"LICENSE", "README.md", "mailgo.example.toml"}

// dist builds all release targets and packs one archive for each.
func dist() error {
	if err := compileAll(); err != nil {
		return err
	}
	// Old archives must not end up in a release.
	if err := os.RemoveAll(distDir); err != nil {
		return err
	}
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return err
	}
	version := strings.TrimPrefix(envOr("MAILGO_BUILD_VERSION", "dev"), "v")
	var sums strings.Builder
	for _, t := range releaseTargets {
		name := fmt.Sprintf("mailgo_%s_%s_%s", version, t.goos, t.goarch)
		file := name + ".tar.zst"
		write := writeTarZst
		if t.goos == "windows" {
			file, write = name+".zip", writeZip
		}
		sum, err := createArchive(filepath.Join(distDir, file), name, t, write)
		if err != nil {
			return fmt.Errorf("create %s: %w", file, err)
		}
		fmt.Fprintf(&sums, "%x  %s\n", sum, file)
		fmt.Println("packed", filepath.Join(distDir, file))
	}
	return os.WriteFile(filepath.Join(distDir, "SHA256SUMS"), []byte(sums.String()), 0o644)
}

type entry struct {
	name    string // in the archive
	content []byte
	mode    os.FileMode
}

func createArchive(path, root string, t target, write func(io.Writer, []entry) error) (sum []byte, err error) {
	binary, err := os.ReadFile(t.output())
	if err != nil {
		return nil, err
	}
	entries := []entry{{root + "/mailgo" + t.exe(), binary, 0o755}}
	for _, name := range extraFiles {
		content, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry{root + "/" + name, content, 0o644})
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	hash := sha256.New()
	if err := write(io.MultiWriter(f, hash), entries); err != nil {
		return nil, err
	}
	return hash.Sum(nil), nil
}

func writeTarZst(w io.Writer, entries []entry) error {
	compressed, err := zstd.NewWriter(w, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressed)
	now := time.Now()
	for _, e := range entries {
		header := &tar.Header{Name: e.name, Mode: int64(e.mode), Size: int64(len(e.content)), ModTime: now}
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if _, err := archive.Write(e.content); err != nil {
			return err
		}
	}
	return errors.Join(archive.Close(), compressed.Close())
}

func writeZip(w io.Writer, entries []entry) error {
	archive := zip.NewWriter(w)
	now := time.Now()
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: now}
		header.SetMode(e.mode)
		file, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err := file.Write(e.content); err != nil {
			return err
		}
	}
	return archive.Close()
}
