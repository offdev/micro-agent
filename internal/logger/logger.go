package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"offdev/micro-agent-go/internal/core"
)

// Package-level singleton state. setupOnce ensures the logger and its underlying
// file are opened exactly once, preventing concurrent writers to the same log file.
var (
	setupOnce sync.Once
	instance  *slog.Logger
	closeFn   func()
)

// ParseVerbosity scans os.Args for -v, -vv, -vvv (and double-dash variants)
// and returns the highest verbosity level found (0 = none, 3 = maximum).
func ParseVerbosity() int {
	level := 0
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-vvv", "--vvv":
			return 3
		case "-vv", "--vv":
			if level < 2 {
				level = 2
			}
		case "-v", "--v":
			if level < 1 {
				level = 1
			}
		}
	}
	return level
}

// Setup configures the global slog logger on the first call and returns it.
// Subsequent calls are no-ops: the already-configured logger and the same
// idempotent close func are returned without touching any file or handler.
//
// In daemon mode, output is written to both os.Stderr and the log file via
// io.MultiWriter. The returned close func flushes and releases the log file
// and is safe to call multiple times.
func Setup(verbosity int, logFile string, daemon bool) (*slog.Logger, func()) {
	setupOnce.Do(func() {
		level := levelFor(verbosity)
		w, rawClose := openLogWriter(logFile, daemon)
		opts := &slog.HandlerOptions{
			Level:     level,
			AddSource: verbosity >= 3,
		}
		h := newColorHandler(w, opts)
		instance = slog.New(h)
		slog.SetDefault(instance)
		var once sync.Once
		closeFn = func() { once.Do(rawClose) }
	})
	return instance, closeFn
}

// levelFor maps a verbosity value (0–3) to the corresponding slog level.
func levelFor(verbosity int) slog.Level {
	switch verbosity {
	case 1:
		return slog.LevelInfo
	case 2:
		return slog.LevelDebug
	case 3:
		return core.LevelTrace
	default:
		return slog.LevelWarn
	}
}

// openLogWriter returns an io.Writer for log output and a close func.
// In daemon mode, output goes to both os.Stderr and the log file simultaneously.
// Falls back to os.Stderr on any error opening the specified file.
func openLogWriter(logFile string, daemon bool) (io.Writer, func()) {
	if logFile == "" {
		return os.Stderr, func() {}
	}
	if err := os.MkdirAll(filepath.Dir(logFile), 0o700); err != nil {
		return os.Stderr, func() {}
	}
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return os.Stderr, func() {}
	}
	if daemon {
		// Daemon mode: log to both stderr (for systemd/process supervision) and the file.
		return io.MultiWriter(os.Stderr, f), func() { _ = f.Close() }
	}
	return f, func() { _ = f.Close() }
}

// ANSI escape sequences for colorHandler output.
const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiRed    = "\033[31m"
	ansiYellow = "\033[33m"
	ansiGreen  = "\033[32m"
	ansiCyan   = "\033[36m"
	ansiGray   = "\033[90m"
)

// newColorHandler returns a colorHandler for w.
// Color format: "15:04:05 LVL message  key=val …"
func newColorHandler(w io.Writer, opts *slog.HandlerOptions) slog.Handler {
	minLevel := slog.LevelInfo
	addSource := false
	if opts != nil {
		if opts.Level != nil {
			minLevel = opts.Level.Level()
		}
		addSource = opts.AddSource
	}
	return &colorHandler{
		w:         w,
		minLevel:  minLevel,
		addSource: addSource,
		mu:        &sync.Mutex{},
	}
}

// colorHandler writes compact, ANSI-colored log lines to a terminal.
// Format: "15:04:05 LVL message  key=val …"
// All copies produced by WithAttrs share the same mutex and writer.
type colorHandler struct {
	w         io.Writer
	minLevel  slog.Level
	addSource bool
	attrs     []slog.Attr
	mu        *sync.Mutex // shared across WithAttrs copies to serialize writes
}

func (h *colorHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.minLevel
}

func (h *colorHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder

	if !r.Time.IsZero() {
		b.WriteString(ansiGray)
		b.WriteString(r.Time.Format("15:04:05"))
		b.WriteString(ansiReset)
		b.WriteByte(' ')
	}

	lc, ls := levelStyle(r.Level)
	b.WriteString(lc)
	b.WriteString(ls)
	b.WriteString(ansiReset)
	b.WriteByte(' ')

	if h.addSource && r.PC != 0 {
		frames := runtime.CallersFrames([]uintptr{r.PC})
		f, _ := frames.Next()
		src := f.File
		if i := strings.LastIndex(src, "/"); i >= 0 {
			src = src[i+1:]
		}
		b.WriteString(ansiGray)
		fmt.Fprintf(&b, "%s:%d ", src, f.Line)
		b.WriteString(ansiReset)
	}

	b.WriteString(ansiBold)
	b.WriteString(r.Message)
	b.WriteString(ansiReset)

	for _, a := range h.attrs {
		appendColorAttr(&b, a)
	}
	r.Attrs(func(a slog.Attr) bool {
		appendColorAttr(&b, a)
		return true
	})

	b.WriteByte('\n')

	h.mu.Lock()
	_, err := io.WriteString(h.w, b.String())
	h.mu.Unlock()
	return err
}

func (h *colorHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h2 := *h
	h2.attrs = make([]slog.Attr, len(h.attrs)+len(attrs))
	copy(h2.attrs, h.attrs)
	copy(h2.attrs[len(h.attrs):], attrs)
	return &h2
}

// WithGroup satisfies slog.Handler; groups are not used in this codebase.
func (h *colorHandler) WithGroup(_ string) slog.Handler { return h }

// levelStyle returns the ANSI color prefix and 3-char label for a slog level.
func levelStyle(l slog.Level) (color, label string) {
	switch {
	case l >= slog.LevelError:
		return ansiRed, "ERR"
	case l >= slog.LevelWarn:
		return ansiYellow, "WRN"
	case l >= slog.LevelInfo:
		return ansiGreen, "INF"
	case l >= slog.LevelDebug:
		return ansiCyan, "DBG"
	default:
		return ansiGray, "TRC"
	}
}

// appendColorAttr writes " key=value" in dim style to b.
func appendColorAttr(b *strings.Builder, a slog.Attr) {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return
	}
	b.WriteByte(' ')
	b.WriteString(ansiDim)
	b.WriteString(a.Key)
	b.WriteByte('=')
	b.WriteString(fmtAttrVal(a.Value))
	b.WriteString(ansiReset)
}

// fmtAttrVal formats a slog.Value for display without unnecessary quotes.
func fmtAttrVal(v slog.Value) string {
	switch v.Kind() {
	case slog.KindString:
		s := v.String()
		if strings.ContainsAny(s, " \t\n\r") {
			return fmt.Sprintf("%q", s)
		}
		return s
	case slog.KindInt64:
		return strconv.FormatInt(v.Int64(), 10)
	case slog.KindUint64:
		return strconv.FormatUint(v.Uint64(), 10)
	case slog.KindFloat64:
		return strconv.FormatFloat(v.Float64(), 'f', -1, 64)
	case slog.KindBool:
		return strconv.FormatBool(v.Bool())
	case slog.KindDuration:
		return v.Duration().String()
	case slog.KindTime:
		return v.Time().Format(time.RFC3339)
	default:
		return fmt.Sprintf("%v", v.Any())
	}
}
