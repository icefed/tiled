package path

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExists(t *testing.T) {
	if !Exists("/") {
		t.Error("Test Exists failed.")
	}
	if !Exists("/usr") {
		t.Error("Test Exists failed.")
	}

	testFile := filepath.Join(t.TempDir(), "test")
	os.WriteFile(testFile, []byte("test"), 0o644)
	if size, exists := ExistsWithSize(testFile); !exists || size != 4 {
		t.Error("Test ExistsWithSize failed.")
	}
}
