package compressor

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"file-compressor/compressor/lzma"
	"file-compressor/utils"
)

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func TestRoundTrip(t *testing.T) {
	random := make([]byte, 100_000)
	rand.Read(random)
	files := map[string][]byte{
		"in/random.bin":        random,
		"in/empty.txt":         {},
		"in/same.txt":          bytes.Repeat([]byte{'a'}, 5000),
		"in/sub/deep/text.txt": []byte(strings.Repeat("hello squirrel ", 2000)),
		"in/sub/unicode😓é.txt": []byte("ünïcödé"),
		"loose.txt":            []byte("single file argument"),
	}

	for _, algo := range []string{"huffman", "lzma"} {
		t.Run(algo, func(t *testing.T) {
			src := t.TempDir()
			for name, data := range files {
				writeFile(t, filepath.Join(src, name), data)
			}

			outDir := t.TempDir()
			archive, _, err := Compress([]string{filepath.Join(src, "in"), filepath.Join(src, "loose.txt")}, outDir, algo, nil)
			if err != nil {
				t.Fatalf("compress: %v", err)
			}

			extractDir := t.TempDir()
			paths, err := Decompress(archive, extractDir, nil)
			if err != nil {
				t.Fatalf("decompress: %v", err)
			}
			if len(paths) != len(files) {
				t.Fatalf("got %d files, want %d: %v", len(paths), len(files), paths)
			}
			for name, want := range files {
				got, err := os.ReadFile(filepath.Join(extractDir, name))
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("%s: content mismatch", name)
				}
			}

			// extracting again must not silently overwrite
			if _, err := Decompress(archive, extractDir, nil); err == nil {
				t.Fatal("expected error when files already exist")
			}
		})
	}
}

func TestCompressFailureLeavesNoArchive(t *testing.T) {
	outDir := t.TempDir()
	if _, _, err := Compress([]string{t.TempDir()}, outDir, "lzma", nil); err == nil {
		t.Fatal("expected error for empty input directory")
	}
	if entries, _ := os.ReadDir(outDir); len(entries) != 0 {
		t.Fatalf("partial archive left behind: %v", entries)
	}
}

func TestOutputInsideInput(t *testing.T) {
	for _, algo := range []string{"huffman", "lzma"} {
		src := t.TempDir()
		random := make([]byte, 50_000)
		rand.Read(random)
		writeFile(t, filepath.Join(src, "in", "random.bin"), random)

		// archive is written inside the tree being walked; it must not include itself
		archive, _, err := Compress([]string{filepath.Join(src, "in")}, filepath.Join(src, "in"), algo, nil)
		if err != nil {
			t.Fatalf("%s: compress: %v", algo, err)
		}
		paths, err := Decompress(archive, t.TempDir(), nil)
		if err != nil || len(paths) != 1 {
			t.Fatalf("%s: got %v, %v; want only random.bin", algo, paths, err)
		}
	}
}

func TestDuplicateNamesRejected(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a", "x.txt"), []byte("a"))
	writeFile(t, filepath.Join(src, "b", "x.txt"), []byte("b"))
	_, _, err := Compress([]string{filepath.Join(src, "a", "x.txt"), filepath.Join(src, "b", "x.txt")}, t.TempDir(), "lzma", nil)
	if err == nil {
		t.Fatal("expected duplicate name error")
	}
}

func TestPathTraversalContained(t *testing.T) {
	src := filepath.Join(t.TempDir(), "evil.txt")
	writeFile(t, src, []byte("pwned"))

	archive := filepath.Join(t.TempDir(), "evil.compressed")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAlgorithm(f, "lzma"); err != nil {
		t.Fatal(err)
	}
	if err := lzma.Zip([]utils.FileData{{Path: src, Name: "../evil.txt", Size: 5}}, f, nil); err != nil {
		t.Fatal(err)
	}
	f.Close()

	root := t.TempDir()
	extractDir := filepath.Join(root, "out")
	if _, err := Decompress(archive, extractDir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "evil.txt")); err == nil {
		t.Fatal("file written outside output directory")
	}
	if _, err := os.Stat(filepath.Join(extractDir, "evil.txt")); err != nil {
		t.Fatal("expected '../evil.txt' to be extracted as 'evil.txt' inside the output directory")
	}
}
