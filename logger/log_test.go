package logger

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func TestColorString(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		contains string
	}{
		{"keyword", "GET /api", string(Green) + "GET" + string(Reset)},
		{"number", "port 8080", string(Cyan) + "8080" + string(Reset)},
		{"hex number", "0xFF", string(Cyan) + "0xFF" + string(Reset)},
		{"float", "latency 3.14ms", string(Cyan) + "3.14" + string(Reset)},
		{"double quoted string", `said "hello world"`, string(Yellow) + `"hello world"` + string(Reset)},
		{"single quoted string", "key 'value'", string(Yellow) + "'value'" + string(Reset)},
		{"error keyword", "error occurred", string(Red) + "error" + string(Reset)},
		{"no match", "plain text", "plain text"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := colorString(tt.input)
			if len(tt.contains) > 0 && !containsStr(result, tt.contains) {
				t.Errorf("colorString(%q) = %q, want it to contain %q", tt.input, result, tt.contains)
			}
		})
	}
}

func containsStr(s, substr string) bool {
	return len(s) >= len(substr) && searchStr(s, substr)
}

func searchStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestAddHighlighter(t *testing.T) {
	before := len(highlighters)
	AddHighlighter(`TODO`, Magenta)
	if len(highlighters) != before+1 {
		t.Fatal("AddHighlighter did not append")
	}

	result := colorString("fix TODO later")
	expected := string(Magenta) + "TODO" + string(Reset)
	if !containsStr(result, expected) {
		t.Errorf("custom highlighter not applied: got %q", result)
	}
}

func TestAddHighlight(t *testing.T) {
	before := len(highlighters)
	AddHighlight("WARN", Yellow)
	if len(highlighters) != before+1 {
		t.Fatal("AddHighlight did not append")
	}

	result := colorString("WARN something")
	expected := string(Yellow) + "WARN" + string(Reset)
	if !containsStr(result, expected) {
		t.Errorf("keyword highlighter not applied: got %q", result)
	}
}

func newTestLogger(buf *bytes.Buffer) *Logger {
	lg := New("TEST", Reset, buf)
	lg.l.SetFlags(0)
	lg.l.SetPrefix("[TEST] ")
	lg.colorOutput = false
	lg.printTime = false
	lg.sync = true
	lg.closed = true
	return lg
}

func TestStackLogs_Consecutive_Identical(t *testing.T) {
	var buf bytes.Buffer
	lg := newTestLogger(&buf)
	lg.stackLogs = true

	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")

	out := buf.String()
	if !strings.Contains(out, "[x2]") {
		t.Errorf("expected [x2] in output, got: %q", out)
	}
	if !strings.Contains(out, "[x3]") {
		t.Errorf("expected [x3] in output, got: %q", out)
	}
	if strings.Contains(out, "[x1]") {
		t.Errorf("should not contain [x1], got: %q", out)
	}
	escape := "\033[A\033[K"
	if c := strings.Count(out, escape); c != 2 {
		t.Errorf("expected 2 escape sequences, got %d", c)
	}
}

func TestStackLogs_Different_Breaks(t *testing.T) {
	var buf bytes.Buffer
	lg := newTestLogger(&buf)
	lg.stackLogs = true

	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")
	lg.Info("Different message")
	lg.Info("Checking guild limits")

	out := buf.String()
	if !strings.Contains(out, "[x2]") {
		t.Errorf("expected [x2] in output, got: %q", out)
	}
	if strings.Contains(out, "[x3]") {
		t.Errorf("should not contain [x3], got: %q", out)
	}
}

func TestStackLogs_Different_Levels(t *testing.T) {
	var buf bytes.Buffer
	lg := newTestLogger(&buf)
	lg.stackLogs = true

	lg.Info("Checking guild limits")
	lg.Warn("Checking guild limits")
	lg.Info("Checking guild limits")

	out := buf.String()
	if strings.Contains(out, "[x2]") {
		t.Errorf("different levels should not stack, got: %q", out)
	}
}

func TestStackLogs_Disabled(t *testing.T) {
	var buf bytes.Buffer
	lg := newTestLogger(&buf)
	lg.stackLogs = false

	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")

	out := buf.String()
	times := strings.Count(out, "Checking guild limits")
	if times != 3 {
		t.Errorf("expected 3 lines, got %d", times)
	}
	if strings.Contains(out, "[x") {
		t.Errorf("should not contain stack counter, got: %q", out)
	}
}

func TestStackLogs_Toggle_Resets(t *testing.T) {
	var buf bytes.Buffer
	lg := newTestLogger(&buf)
	lg.stackLogs = true

	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")

	lg.SetStackLogs(false)
	lg.SetStackLogs(true)

	lg.Info("Checking guild limits")
	lg.Info("Checking guild limits")

	out := buf.String()
	if c := strings.Count(out, "[x2]"); c != 2 {
		t.Errorf("expected two separate [x2] groups after toggle, got %d", c)
	}
}

func TestStackLogs_Other_Logger_Breaks(t *testing.T) {
	var buf bytes.Buffer
	first := newTestLogger(&buf)
	second := newTestLogger(&buf)

	first.Info("Checking guild limits")
	second.Info("From the other logger")
	first.Info("Checking guild limits")

	if out := buf.String(); strings.Contains(out, "\033[A") {
		t.Errorf("the line of the other logger was erased, got: %q", out)
	}
}

func TestLevelOff(t *testing.T) {
	t.Setenv("LOGGER_LEVEL", "off")
	var buf bytes.Buffer
	lg := New("TEST", Reset, &buf)

	lg.Print("nothing")
	lg.Error("nothing")
	lg.Close()

	if out := buf.String(); out != "" {
		t.Errorf("expected no output, got: %q", out)
	}
}

func TestLogAfterClose(t *testing.T) {
	var buf bytes.Buffer
	lg := New("TEST", Reset, &buf)

	lg.Info("before")
	lg.Close()
	lg.Info("after")
	lg.Close()

	out := buf.String()
	if !strings.Contains(out, "before") || !strings.Contains(out, "after") {
		t.Errorf("expected both lines, got: %q", out)
	}
}

// Many goroutines log while the logger closes, run it with -race
func TestLogDuringClose(t *testing.T) {
	const goroutines, messages = 8, 200
	var buf bytes.Buffer
	lg := New("TEST", Reset, &buf)
	lg.stackLogs = false

	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range messages {
				lg.Info("line")
			}
		})
	}
	lg.Close()
	wg.Wait()

	if lines := strings.Count(buf.String(), "\n"); lines != goroutines*messages {
		t.Errorf("expected %d lines, got %d", goroutines*messages, lines)
	}
}

func TestNoColors(t *testing.T) {
	t.Setenv("LOGGER_COLORS", "false")
	var buf bytes.Buffer
	lg := New("TEST", Red, &buf)

	lg.SetPrintTime(false)
	lg.Info("Loaded", "the", "state")
	lg.Close()

	if out := buf.String(); out != "[TEST] [I]   Loaded the state\n" {
		t.Errorf("got: %q", out)
	}
}

func TestGlobalKeepsAllLoggers(t *testing.T) {
	t.Setenv("LOGGER_GLOBAL", "true")
	first := New("FIRST", Reset)
	second := New("SECOND", Reset)

	if GetLogger("FIRST") != first || GetLogger("SECOND") != second {
		t.Error("expected both loggers in the global list")
	}
}

func TestHyperlinkIsNotColored(t *testing.T) {
	start := "\033]8;;http://localhost:8080\033\\"
	if result := colorString(Hyperlink("http://localhost:8080", "port 8080")); !strings.HasPrefix(result, start) {
		t.Errorf("the link was changed: %q", result)
	}
}

// Fatal ends the program, so the test runs itself as a second program
func TestFatal(t *testing.T) {
	if os.Getenv("TEST_FATAL") == "true" {
		other := New("OTHER", Reset)
		lg := New("TEST", Reset)
		other.Info("waiting line")
		lg.Fatal("last line")
		os.Stdout.WriteString("still running")
		os.Exit(0)
	}

	for _, level := range []string{"all", "off"} {
		t.Run(level, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestFatal$")
			cmd.Env = append(os.Environ(), "TEST_FATAL=true", "LOGGER_LEVEL="+level)
			out, _ := cmd.Output()

			if code := cmd.ProcessState.ExitCode(); code != 1 {
				t.Errorf("expected exit code 1, got %d", code)
			}
			if strings.Contains(string(out), "still running") {
				t.Error("the program went on after Fatal")
			}
			logged := strings.Contains(string(out), "waiting line") && strings.Contains(string(out), "last line")
			if logged != (level == "all") {
				t.Errorf("wrong output: %q", out)
			}
		})
	}
}
