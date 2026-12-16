package cmd

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/JakeTRogers/getRelease/v2/internal/status"
)

// What each number of -v adds to the output.
const (
	// verboseSteps prints the details of each step of an Install or Upgrade.
	verboseSteps = iota + 1
	// verboseLog prints the debug log too.
	verboseLog
)

// verbosity returns how many times cmd was given --verbose.
func verbosity(cmd *cobra.Command) int {
	count, _ := cmd.Flags().GetCount("verbose")
	return count
}

// newLogHandler returns what writes the log to w. Warnings are written at every
// verbosity, since they report problems such as a skipped History record: as
// status lines, until verboseLog asks for the log itself.
func newLogHandler(w io.Writer, verbosity int) slog.Handler {
	if verbosity >= verboseLog {
		return slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
	}
	return newWarningHandler(w)
}

// warningHandler writes each warning logged as a status line, with its
// attributes at the end as slog.TextHandler writes them. It drops every
// record below a warning.
type warningHandler struct {
	out io.Writer
	// attrs writes a record's attributes, and nothing else of it, to buf.
	attrs slog.Handler
	// buf is shared with the handlers derived from this one, as is mu, which
	// guards it.
	buf *bytes.Buffer
	mu  *sync.Mutex
}

func newWarningHandler(w io.Writer) *warningHandler {
	buf := &bytes.Buffer{}
	builtIn := []string{slog.TimeKey, slog.LevelKey, slog.MessageKey}
	attrs := slog.NewTextHandler(buf, &slog.HandlerOptions{
		Level: slog.LevelWarn,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && slices.Contains(builtIn, a.Key) {
				return slog.Attr{}
			}
			return a
		},
	})
	return &warningHandler{out: w, attrs: attrs, buf: buf, mu: &sync.Mutex{}}
}

func (h *warningHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.attrs.Enabled(ctx, level)
}

func (h *warningHandler) Handle(ctx context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.buf.Reset()
	if err := h.attrs.Handle(ctx, r); err != nil {
		return err
	}
	return printStatus(h.out, status.Warning, "%s", strings.TrimSpace("Warning: "+r.Message+" "+h.buf.String()))
}

func (h *warningHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	derived := *h
	derived.attrs = h.attrs.WithAttrs(attrs)
	return &derived
}

func (h *warningHandler) WithGroup(name string) slog.Handler {
	derived := *h
	derived.attrs = h.attrs.WithGroup(name)
	return &derived
}
