package manazashi

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeScanFixture(t *testing.T, count int) (string, []string) {
	t.Helper()
	root := t.TempDir()
	paths := make([]string, count)
	for i := range paths {
		extension, source := "rb", fmt.Sprintf("def method_%d\nend\n", i)
		if i%2 == 1 {
			// Vary the work per file so completion order differs from walk order.
			extension, source = "rs", strings.Repeat("// filler\n", (count-i)*20)+fmt.Sprintf("fn function_%d() {}\n", i)
		}
		paths[i] = filepath.Join(root, fmt.Sprintf("file_%04d.%s", i, extension))
		if err := os.WriteFile(paths[i], []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, paths
}

func walkPaths(paths []string) func(func(string, fs.FileInfo) error) error {
	return func(fn func(string, fs.FileInfo) error) error {
		for _, path := range paths {
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if err := fn(path, info); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestScanOrderedEmitsWalkOrder(t *testing.T) {
	root, paths := writeScanFixture(t, 200)
	next := 0
	err := scanOrdered(root, defaultBuildConfig(), walkPaths(paths), func(index fileIndex, err error) error {
		if err != nil {
			return err
		}
		if want := filepath.Base(paths[next]); index.path != want {
			return fmt.Errorf("file %d = %q, want %q", next, index.path, want)
		}
		if len(index.symbols) != 1 {
			return fmt.Errorf("%s symbols = %d, want 1", index.path, len(index.symbols))
		}
		next++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if next != len(paths) {
		t.Fatalf("emitted %d files, want %d", next, len(paths))
	}
}

func TestScanOrderedStopsOnErrors(t *testing.T) {
	root, paths := writeScanFixture(t, 200)
	wantErr := errors.New("stop")
	emitted := 0
	err := scanOrdered(root, defaultBuildConfig(), walkPaths(paths), func(fileIndex, error) error {
		emitted++
		return wantErr
	})
	if !errors.Is(err, wantErr) || emitted != 1 {
		t.Fatalf("emit error = %v after %d files, want %v after 1", err, emitted, wantErr)
	}

	walk := func(fn func(string, fs.FileInfo) error) error {
		if err := walkPaths(paths[:3])(fn); err != nil {
			return err
		}
		return wantErr
	}
	emitted = 0
	err = scanOrdered(root, defaultBuildConfig(), walk, func(fileIndex, error) error {
		emitted++
		return nil
	})
	if !errors.Is(err, wantErr) || emitted != 3 {
		t.Fatalf("walk error = %v after %d files, want %v after 3", err, emitted, wantErr)
	}
}
