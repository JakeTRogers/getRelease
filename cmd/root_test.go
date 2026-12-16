package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/selector"
)

func TestReportError(t *testing.T) {
	t.Parallel()

	rateLimit := &github.RateLimitError{ResetAt: time.Date(2026, time.October, 5, 12, 0, 0, 0, time.UTC)}
	tests := []struct {
		name       string
		err        error
		wantCode   int
		wantOutput string
	}{
		{name: "cancelled prompt", err: fmt.Errorf("selecting asset: %w", selector.ErrCancelled), wantCode: 2},
		{name: "rate limit drops wrapping", err: fmt.Errorf("fetching release: %w", rateLimit), wantCode: 1, wantOutput: "🔴 Error: " + rateLimit.Error() + "\n"},
		{
			name: "several lines have one marker", err: errors.New("upgrade --all completed with failures:\ncli/tool: boom"),
			wantCode: 1, wantOutput: "🔴 Error: upgrade --all completed with failures:\ncli/tool: boom\n",
		},
		{name: "other error", err: errors.New("boom"), wantCode: 1, wantOutput: "🔴 Error: boom\n"},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		if got := reportError(&out, tt.err); got != tt.wantCode {
			t.Errorf("%s: reportError() = %d, want %d", tt.name, got, tt.wantCode)
		}
		if out.String() != tt.wantOutput {
			t.Errorf("%s: reportError() wrote %q, want %q", tt.name, out.String(), tt.wantOutput)
		}
	}
}
