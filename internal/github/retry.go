package github

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	// maxAttempts is how many times the Client tries a request that keeps
	// failing in a way that trying again may fix.
	maxAttempts = 3
	// firstBackoff is the wait before the second attempt. Each wait after it
	// is twice the one before.
	firstBackoff = time.Second
	// maxRateLimitWait is the longest Retry-After the Client waits out.
	maxRateLimitWait = 60 * time.Second
)

// Wait is a pause the Client takes before it tries a request again.
type Wait struct {
	// Reason says why the last attempt failed.
	Reason string
	// Duration is how long the Client waits.
	Duration time.Duration
	// Attempt is the attempt the Client makes after the wait, counting from
	// 1, and Attempts is how many it makes at most.
	Attempt, Attempts int
}

// WithWaitReporter has the client tell report about each Wait before it
// starts, and returns the client for chaining.
func (c *Client) WithWaitReporter(report func(Wait)) *Client {
	c.reportWait = report
	return c
}

// retry calls try until it succeeds, fails in a way that trying again cannot
// fix, or has been called maxAttempts times, and returns what the last call
// returned. Before each call after the first, c waits as retryWait says.
func retry[T any](c *Client, try func() (T, error)) (T, error) {
	for attempt := 1; ; attempt++ {
		result, err := try()
		if err == nil || attempt == maxAttempts {
			return result, err
		}
		wait, ok := retryWait(err, attempt)
		if !ok {
			return result, err
		}
		wait.Attempt, wait.Attempts = attempt+1, maxAttempts
		c.wait(wait)
	}
}

// retryWait returns the Wait before trying a request again after attempt
// failed with err, when trying again may fix it. A secondary rate limit is
// waited out when its Retry-After asks for maxRateLimitWait or less, 0
// included, and the hourly limit never is. Any other failure trying again may
// fix waits firstBackoff, doubled for each attempt after the first.
func retryWait(err error, attempt int) (Wait, bool) {
	if rateErr, ok := errors.AsType[*RateLimitError](err); ok {
		if !rateErr.waitable || rateErr.retryAfter > maxRateLimitWait {
			return Wait{}, false
		}
		return Wait{Reason: "GitHub API secondary rate limit exceeded", Duration: rateErr.retryAfter}, true
	}
	reason, ok := retryReason(err)
	return Wait{Reason: reason, Duration: firstBackoff << (attempt - 1)}, ok
}

// wait reports w, then pauses for as long as it says.
func (c *Client) wait(w Wait) {
	if c.reportWait != nil {
		c.reportWait(w)
	}
	sleep := c.sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	sleep(w.Duration)
}

// retryReason says why err is a failure that trying again may fix, when it is
// one.
func retryReason(err error) (string, bool) {
	if status, ok := failedStatus(err); ok && status >= http.StatusInternalServerError {
		return strings.TrimSpace(fmt.Sprintf("GitHub answered %d %s", status, http.StatusText(status))), true
	}
	if errors.Is(err, errDownloadStalled) {
		return "The download stalled", true
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return "The request to GitHub timed out", true
	}
	if dropped(err) {
		return "The connection to GitHub dropped", true
	}
	return "", false
}

// dropped reports whether err ended a connection that was open: the response
// stopped before its end, or reading or writing failed, as when the other end
// resets the connection. Failing to connect at all is not dropping.
func dropped(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && (opErr.Op == "read" || opErr.Op == "write")
}

// failedStatus returns the status of the response err reports, when err is
// the Client's error for a status it has no other error for.
func failedStatus(err error) (int, bool) {
	statusErr, ok := errors.AsType[*statusError](err)
	if !ok {
		return 0, false
	}
	return statusErr.status, true
}
