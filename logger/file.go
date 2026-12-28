package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"
)

// Names of the log files, as layouts for time.Format
const (
	dailyFileName = "2006-01-02.log"
	startFileName = "2006-01-02_15-04-05.log"
)

const (
	logDirMode  = 0o755
	logFileMode = 0o644
)

// Colors and cursor movement, for example "\033[31m" and "\033[A"
var terminalCode = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// Start and end of a link from Hyperlink
var terminalLink = regexp.MustCompile(`\x1b\]8;;[^\x1b]*\x1b\\`)

// sharedLogFile returns the log file of the program, all loggers use the same one.
// It is nil when LOGGER_DIR is not set.
var sharedLogFile = sync.OnceValue(newPlainWriter)

// plainWriter writes the log lines to a file, without colors and terminal control codes
type plainWriter struct {
	mu    sync.Mutex
	dir   string
	daily bool // new file every day, instead of one file per start
	name  string
	file  *os.File
}

func newPlainWriter() *plainWriter {
	dir := os.Getenv("LOGGER_DIR")
	if dir == "" {
		return nil
	}
	daily, err := strconv.ParseBool(os.Getenv("LOGGER_DAILY"))
	if err != nil {
		daily = false
	}

	pw := &plainWriter{dir: dir, daily: daily}
	if daily {
		pw.openLogFile(time.Now().Format(dailyFileName))
	} else {
		pw.openLogFile(time.Now().Format(startFileName))
	}
	return pw
}

// openLogFile opens the file with this name in the log folder and closes the old one.
// Without the new file the program goes on: it keeps the old file, or logs only to the terminal.
func (pw *plainWriter) openLogFile(name string) {
	pw.name = name // also after an error, so that it is not tried again on every line

	if err := os.MkdirAll(pw.dir, logDirMode); err != nil {
		fmt.Fprintln(os.Stderr, "Can't make the log folder:", err)
		return
	}
	// Append, because a daily file can have lines from an earlier start
	file, err := os.OpenFile(filepath.Join(pw.dir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, logFileMode)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Can't open the log file:", err)
		return
	}

	if pw.file != nil {
		pw.file.Close()
	}
	pw.file = file
}

// Write writes one line directly to the file, so no line is lost when the program stops
func (pw *plainWriter) Write(line []byte) (int, error) {
	pw.mu.Lock()
	defer pw.mu.Unlock()

	if today := time.Now().Format(dailyFileName); pw.daily && today != pw.name {
		pw.openLogFile(today)
	}

	// The colors go first, because the highlighter also puts them into the links
	plain := terminalCode.ReplaceAll(line, nil)
	plain = terminalLink.ReplaceAll(plain, nil)

	if pw.file != nil && len(plain) > 0 {
		if _, err := pw.file.Write(plain); err != nil {
			return 0, err
		}
	}
	return len(line), nil
}
