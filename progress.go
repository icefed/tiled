package tiled

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"

	"golang.org/x/term"
)

var (
	progressPrintMutex sync.Mutex

	nLines int
)

func printProgress(s string) {
	progressPrintMutex.Lock()
	defer progressPrintMutex.Unlock()

	var buf bytes.Buffer
	// clear output
	for i := 0; i < nLines-1; i++ {
		buf.WriteString(MoveUp)
		buf.WriteString(EraseLine)
		buf.WriteString(MoveToStartOfLine)
	}

	w, _, _ := term.GetSize(int(os.Stdout.Fd()))
	lines := strings.Split(strings.TrimSpace(s), "\n")
	nLines = len(lines)
	for _, line := range lines {
		if len(line) > w {
			nLines += len(line) / w
		}
		buf.WriteString(line)
		buf.WriteString("\n")
	}
	nLines++
	fmt.Fprint(os.Stdout, buf.String())
}

const (
	EraseLine         = "\x1b[2K"
	MoveToStartOfLine = "\x1b[1G"
	MoveUp            = "\x1b[1A"
)
