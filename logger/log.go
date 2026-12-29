package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// ANSI colors
type Color string

const (
	Reset Color = "\033[0m"

	// Regular colors
	Black   Color = "\033[30m"
	Red     Color = "\033[31m"
	Green   Color = "\033[32m"
	Yellow  Color = "\033[33m"
	Blue    Color = "\033[34m"
	Magenta Color = "\033[35m"
	Cyan    Color = "\033[36m"
	White   Color = "\033[37m"
	Grey    Color = "\033[90m"

	// Bright colors
	BrightRed     Color = "\033[91m"
	BrightGreen   Color = "\033[92m"
	BrightYellow  Color = "\033[93m"
	BrightBlue    Color = "\033[94m"
	BrightMagenta Color = "\033[95m"
	BrightCyan    Color = "\033[96m"
	BrightWhite   Color = "\033[97m"
)

// Highlighter pairs a regex pattern with a color
type Highlighter struct {
	Pattern *regexp.Regexp
	Color   Color
}

// Log message struct for channel
type logMessage struct {
	level LogLevel
	msg   string
}

// Logger wraps log.Logger and a channel for async logging
type Logger struct {
	l      *log.Logger
	logCh  chan logMessage
	done   chan struct{}
	closed bool

	closeMu sync.RWMutex // Close waits until no message is being sent to logCh

	printTime   bool
	maxLogLevel LogLevel
	sync        bool
	colorOutput bool
	stackLogs   bool

	color  Color
	module string

	lastMsg   string
	lastLevel LogLevel
	lastCount int
}

type LogLevel int

const (
	LevelPrint LogLevel = iota
	LevelDebug
	LevelInfo
	LevelWarn
	LevelError
	LevelFatal
	LevelDisabled // above every message, so nothing is logged
)

var loggers map[string]*Logger

// Every logger, so that Fatal can flush all of them
var (
	allLoggers   []*Logger
	allLoggersMu sync.Mutex
)

// The loggers share the terminal, so only one prints at a time
var (
	printMu     sync.Mutex
	lastPrinted *Logger // the logger of the last line
)

var highlighters []Highlighter

// Default highlights
func init() {
	// Keywords
	keywords := map[string]Color{
		"OK":    Green,
		"ERROR": Red,
		"FAIL":  Red,

		// HTTP Methods
		"GET":     Green,
		"POST":    Blue,
		"PUT":     Yellow,
		"DELETE":  Cyan,
		"PATCH":   Magenta,
		"OPTIONS": Cyan,
		"HEAD":    Blue,

		// Errors
		"error": Red,
		"Error": Red,
	}

	for word, color := range keywords {
		highlighters = append(highlighters, Highlighter{
			Pattern: regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`),
			Color:   color,
		})
	}

	// Strings (double-quoted and single-quoted)
	AddHighlighter(`"[^"]*"|'[^']*'`, Yellow)

	// Numbers (integers, floats, hex)
	AddHighlighter(`0x[0-9A-Fa-f]+|\b\d+\.\d+|\b\d+\b`, Cyan)
}

// AddHighlighter adds a regex pattern with a color to the highlighter list
func AddHighlighter(pattern string, color Color) {
	highlighters = append(highlighters, Highlighter{
		Pattern: regexp.MustCompile(pattern),
		Color:   color,
	})
}

// New creates a new async logger
func New(module string, color Color, writers ...io.Writer) *Logger {
	// Defaults
	sync := false
	printTime := true
	level := LevelPrint
	colorOutput := true
	fast := false
	global := true

	levelStr := os.Getenv("LOGGER_LEVEL")
	if levelStr != "" {
		switch levelStr {
		case "disabled", "none", "off":
			level = LevelDisabled
		case "debug":
			level = LevelDebug
		case "info":
			level = LevelInfo
		case "warn":
			level = LevelWarn
		case "error":
			level = LevelError
		case "fatal":
			level = LevelFatal
		case "all":
			level = LevelPrint
		}
	}

	sync, err := strconv.ParseBool(os.Getenv("LOGGER_SYNC"))
	if err != nil {
		sync = false
	}
	printTime, err = strconv.ParseBool(os.Getenv("LOGGER_TIME"))
	if err != nil {
		printTime = true
	}
	colorOutput, err = strconv.ParseBool(os.Getenv("LOGGER_COLORS"))
	if err != nil {
		colorOutput = true
	}
	fast, err = strconv.ParseBool(os.Getenv("LOGGER_FAST"))
	if err != nil {
		fast = false
	}
	global, err = strconv.ParseBool(os.Getenv("LOGGER_GLOBAL"))
	if err != nil {
		global = false
	}
	stackLogs, err := strconv.ParseBool(os.Getenv("LOGGER_STACK"))
	if err != nil {
		stackLogs = true
	}

	if fast {
		level = LevelPrint
		sync = true
		printTime = false
		colorOutput = false
		global = false
	}

	if global && loggers == nil {
		loggers = make(map[string]*Logger)
	}

	out := io.MultiWriter(os.Stdout)
	if len(writers) > 0 {
		out = io.MultiWriter(writers...)
	}
	if file := sharedLogFile(); file != nil {
		out = io.MultiWriter(out, file)
	}

	prefix := fmt.Sprintf("%s[%s]%s ", color, module, Grey)
	if !colorOutput {
		prefix = fmt.Sprintf("[%s] ", module)
	}
	lg := &Logger{
		l:           log.New(out, prefix, log.LstdFlags),
		logCh:       make(chan logMessage, 100), // buffered channel
		done:        make(chan struct{}),
		maxLogLevel: level,
		printTime:   printTime,
		sync:        sync,
		colorOutput: colorOutput,
		stackLogs:   stackLogs,
		color:       color,
		module:      module,
	}

	if global {
		loggers[module] = lg
	}
	allLoggersMu.Lock()
	allLoggers = append(allLoggers, lg)
	allLoggersMu.Unlock()

	// start logger goroutine
	if !sync {
		go lg.run()
	} else {
		lg.closed = true
	}

	if !lg.printTime {
		lg.l.SetFlags(0)
	} else {
		lg.l.SetFlags(log.LstdFlags)
	}

	return lg
}

func GetLogger(module string) *Logger {
	return loggers[module]
}

func CloseAll() {
	for _, lg := range loggers {
		lg.Close()
	}
}

func (lg *Logger) SetLevel(level LogLevel) {
	lg.maxLogLevel = level
}

func (lg *Logger) SetSync(sync bool) {
	lg.sync = sync
}

func AddHighlight(word string, color Color) {
	AddHighlighter(`\b`+regexp.QuoteMeta(word)+`\b`, color)
}

func (lg *Logger) SetPrintTime(print bool) {
	lg.printTime = print
	if print {
		lg.l.SetFlags(log.LstdFlags)
	} else {
		lg.l.SetFlags(0)
	}
}

func (lg *Logger) SetStackLogs(stack bool) {
	lg.stackLogs = stack
	if !stack {
		lg.lastMsg = ""
		lg.lastCount = 0
	}
}

// run listens on the channel and prints messages
func (lg *Logger) run() {
	for m := range lg.logCh {
		if m.level < lg.maxLogLevel {
			continue
		}
		lg.printer(m)
	}
	close(lg.done)
}
func (lg *Logger) printer(m logMessage) {
	if m.level < lg.maxLogLevel {
		return
	}

	printMu.Lock()
	defer printMu.Unlock()

	msg := m.msg
	if lg.colorOutput {
		msg = colorString(msg) // color the content
	}

	if lg.stackLogs {
		// Only when the last line is from this logger, else the line of another one is erased
		if lastPrinted == lg && m.level == lg.lastLevel && m.msg == lg.lastMsg && lg.lastCount > 0 {
			lg.lastCount++
			fmt.Fprint(lg.l.Writer(), "\033[A\033[K")
			msg = strings.TrimSuffix(msg, "\n") + fmt.Sprintf(" [x%d]\n", lg.lastCount)
		} else {
			lg.lastMsg = m.msg
			lg.lastLevel = m.level
			lg.lastCount = 1
		}
	}
	lastPrinted = lg

	switch m.level {
	case LevelInfo:
		if lg.colorOutput {
			lg.l.Printf("%s[I]%s   %s", Blue, Reset, msg)
		} else {
			lg.l.Printf("[I]   %s", msg)
		}
	case LevelWarn:
		if lg.colorOutput {
			lg.l.Printf("%s[W] ? %s%s", Yellow, Reset, msg)
		} else {
			lg.l.Printf("[W] ? %s", msg)
		}
	case LevelError:
		if lg.colorOutput {
			lg.l.Printf("%s<E> ! %s%s", Red, Reset, msg)
		} else {
			lg.l.Printf("<E> ! %s", msg)
		}
	case LevelDebug:
		if lg.colorOutput {
			lg.l.Printf("%s[D]%s   %s", Grey, Reset, msg)
		} else {
			lg.l.Printf("[D]   %s", msg)
		}
	case LevelFatal:
		if lg.colorOutput {
			lg.l.Printf("%s<F>!!! %s%s", Red, Reset, msg)
		} else {
			lg.l.Printf("<F>!!! %s", msg)
		}
	default:
		if lg.colorOutput {
			// The prefix ends in Grey for the timestamp: reset it, so the message has the
			// terminal's own colour like the messages of the other levels
			lg.l.Printf("%s%s", Reset, msg)
		} else {
			lg.l.Printf("%s", msg)
		}
	}
}

var msgPool = sync.Pool{
	New: func() any {
		return new(logMessage)
	},
}

// Log pushes a message to the log channel
func (lg *Logger) Log(level LogLevel, v ...any) {
	if level == LevelFatal {
		defer lg.exit() // also when the message itself is not logged
	}
	if level < lg.maxLogLevel {
		return
	}
	m := msgPool.Get().(*logMessage)
	m.level = level
	m.msg = colorString(fmt.Sprintln(v...))

	if !lg.colorOutput {
		m.msg = fmt.Sprintln(v...)
	}
	lg.closeMu.RLock()
	if lg.sync || lg.closed {
		lg.printer(*m)
	} else {
		lg.logCh <- *m
	}
	lg.closeMu.RUnlock()
	msgPool.Put(m)
}

// Info pushes a message to the log channel
func (lg *Logger) Info(v ...any) {
	lg.Log(LevelInfo, v...)
}

// Warn pushes a message to the log channel
func (lg *Logger) Warn(v ...any) {
	lg.Log(LevelWarn, v...)
}

// Error pushes a message to the log channel
func (lg *Logger) Error(v ...any) {
	lg.Log(LevelError, v...)
}

func (lg *Logger) Debug(v ...any) {
	lg.Log(LevelDebug, v...)
}

// Print pushes a colored message to the log channel
func (lg *Logger) Print(v ...any) {
	lg.Log(LevelPrint, v...)
}

// Fatal logs a message, writes the waiting messages of every logger and exits
func (lg *Logger) Fatal(v ...any) {
	lg.Log(LevelFatal, v...)
}

// exit writes the waiting messages of every logger, this one first, and ends the program
func (lg *Logger) exit() {
	lg.Close()

	allLoggersMu.Lock()
	for _, other := range allLoggers {
		other.Close()
	}
	os.Exit(1)
}

func Hyperlink(url string, v ...any) string {
	return fmt.Sprintf("\033]8;;%s\033\\%s\033]8;;\033\\", url, fmt.Sprint(v...))
}

// Close the logger (flushes remaining messages). Later messages are printed directly
func (lg *Logger) Close() {
	lg.closeMu.Lock()
	defer lg.closeMu.Unlock()

	if !lg.closed {
		close(lg.logCh)
		<-lg.done
		lg.closed = true
	}
}

func ColorString(c Color, s ...any) string {
	return fmt.Sprintf("%s%s%s", c, fmt.Sprint(s...), Reset)
}

// colorString applies all highlighters in order
func colorString(s string) string {
	// The codes of a Hyperlink stay as they are, a color inside breaks the link
	if link := terminalLink.FindStringIndex(s); link != nil {
		return colorString(s[:link[0]]) + s[link[0]:link[1]] + colorString(s[link[1]:])
	}

	for _, h := range highlighters {
		s = h.Pattern.ReplaceAllStringFunc(s, func(match string) string {
			return string(h.Color) + match + string(Reset)
		})
	}
	return s
}
