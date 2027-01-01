package path

import (
	"fmt"
	"os"
	"path"
	"strings"
)

// ExistsWithSize check path exists and return file size if exists
func ExistsWithSize(path string) (int64, bool) {
	stat, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, false
		}
	}
	return stat.Size(), true
}

// Exists check path exists
func Exists(path string) bool {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// RenewName check file exists and generate a new filename
func RenewName(dir string, filename string) (rename string) {
	rename = filename
	index := strings.LastIndex(filename, ".")
	for i := 0; ; i++ {
		if !Exists(path.Join(dir, rename)) {
			break
		}
		if index == -1 {
			rename = fmt.Sprintf("%s(%d)", filename, i+1)
			continue
		}
		rename = fmt.Sprintf("%s(%d)%s", filename[:index], i+1, filename[index:])
	}
	return rename
}
