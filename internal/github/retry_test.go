package github

import (
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// recordWaits has client report each Wait to the slice it returns, and take
// none of them: the clock is the test's. It checks that each pause the client
// would take lasts as long as the Wait reported before it says.
func recordWaits(t *testing.T, client *Client) *[]Wait {
	t.Helper()

	waits := &[]Wait{}
	client.WithWaitReporter(func(w Wait) { *waits = append(*waits, w) })
	client.sleep = func(d time.Duration) {
		if len(*waits) == 0 || (*waits)[len(*waits)-1].Duration != d {
			t.Errorf("paused %s after the Waits %+v, want each pause reported first", d, *waits)
		}
	}
	return waits
}

// inTurn answers each request with the next of responses, and every request
// after the last with the last. It counts the requests in requests.
func inTurn(requests *atomic.Int32, responses ...http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		responses[min(int(requests.Add(1)), len(responses))-1](w, r)
	}
}

// answer returns a response with status and the given header names and
// values, in pairs.
func answer(status int, header ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		http.Error(w, "<html>Unicorn!</html>", status)
	}
}

// hang sends no response until the client gives up, for at most 5 seconds so
// that a client that never does cannot hang the test server's Close.
func hang(_ http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(5 * time.Second):
	}
}

// drop closes the connection without a response. With reset, it closes it
// with a TCP reset rather than in the orderly way.
func drop(reset bool) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		if reset {
			if err := conn.(*net.TCPConn).SetLinger(0); err != nil {
				panic(err)
			}
		}
		_ = conn.Close()
	}
}

// cutShort sends the first bytes of a response body and drops the connection
// before the rest.
func cutShort(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "100")
	_, _ = io.WriteString(w, `{"tag_name"`)
}

// releaseV1 is the response for a Release tagged v1.0.0.
func releaseV1(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, `{"tag_name": "v1.0.0"}`)
}

// waitFor returns the Waits before attempts 2 and 3 when each attempt before
// them failed for reason, up to the number of Waits given.
func waitFor(reason string, waits int) []Wait {
	all := []Wait{
		{Reason: reason, Duration: time.Second, Attempt: 2, Attempts: 3},
		{Reason: reason, Duration: 2 * time.Second, Attempt: 3, Attempts: 3},
	}
	return all[:waits]
}

// rateLimitWait is the Wait before attempt for a secondary rate limit whose
// Retry-After asked for seconds.
func rateLimitWait(seconds, attempt int) Wait {
	return Wait{Reason: "GitHub API secondary rate limit exceeded", Duration: time.Duration(seconds) * time.Second, Attempt: attempt, Attempts: 3}
}

func TestClient_RetriesAPIRequests(t *testing.T) {
	t.Parallel()

	resetSoon := strconv.FormatInt(time.Now().Add(30*time.Second).Unix(), 10)

	tests := []struct {
		name      string
		responses []http.HandlerFunc
		// refused leaves nothing listening for the request.
		refused bool
		// wantErr is part of the error, or empty when the Release is
		// returned.
		wantErr      string
		wantWaits    []Wait
		wantRequests int32
	}{
		{
			name:      "server error once",
			responses: []http.HandlerFunc{answer(http.StatusServiceUnavailable), releaseV1},
			wantWaits: waitFor("GitHub answered 503 Service Unavailable", 1), wantRequests: 2,
		},
		{
			name:      "server error every time",
			responses: []http.HandlerFunc{answer(http.StatusBadGateway)},
			wantErr:   "unexpected status 502", wantWaits: waitFor("GitHub answered 502 Bad Gateway", 2), wantRequests: 3,
		},
		{
			name:      "timeout",
			responses: []http.HandlerFunc{hang, releaseV1},
			wantWaits: waitFor("The request to GitHub timed out", 1), wantRequests: 2,
		},
		{
			name:      "connection dropped before the response",
			responses: []http.HandlerFunc{drop(false), releaseV1},
			wantWaits: waitFor("The connection to GitHub dropped", 1), wantRequests: 2,
		},
		{
			name:      "connection reset",
			responses: []http.HandlerFunc{drop(true), releaseV1},
			wantWaits: waitFor("The connection to GitHub dropped", 1), wantRequests: 2,
		},
		{
			name:      "connection dropped during the response",
			responses: []http.HandlerFunc{cutShort, cutShort, releaseV1},
			wantWaits: waitFor("The connection to GitHub dropped", 2), wantRequests: 3,
		},
		{
			name:      "bad request",
			responses: []http.HandlerFunc{answer(http.StatusBadRequest), releaseV1},
			wantErr:   "unexpected status 400", wantRequests: 1,
		},
		{
			name:      "unauthorized",
			responses: []http.HandlerFunc{answer(http.StatusUnauthorized), releaseV1},
			wantErr:   "authentication failed", wantRequests: 1,
		},
		{
			name:      "forbidden",
			responses: []http.HandlerFunc{answer(http.StatusForbidden), releaseV1},
			wantErr:   "forbidden", wantRequests: 1,
		},
		{
			name:    "connection refused",
			refused: true,
			wantErr: "connection refused",
		},
		{
			name:      "secondary rate limit asking for 60 seconds",
			responses: []http.HandlerFunc{answer(http.StatusForbidden, "Retry-After", "60", "X-RateLimit-Remaining", "4000"), releaseV1},
			wantWaits: []Wait{rateLimitWait(60, 2)}, wantRequests: 2,
		},
		{
			name:      "secondary rate limit asking for 0 seconds",
			responses: []http.HandlerFunc{answer(http.StatusTooManyRequests, "Retry-After", "0"), releaseV1},
			wantWaits: []Wait{rateLimitWait(0, 2)}, wantRequests: 2,
		},
		{
			name:      "secondary rate limit asking for 61 seconds",
			responses: []http.HandlerFunc{answer(http.StatusTooManyRequests, "Retry-After", "61"), releaseV1},
			wantErr:   "secondary rate limit exceeded; retry after", wantRequests: 1,
		},
		{
			name:      "secondary rate limit every time",
			responses: []http.HandlerFunc{answer(http.StatusTooManyRequests, "Retry-After", "30")},
			wantErr:   "secondary rate limit exceeded; retry after", wantWaits: []Wait{rateLimitWait(30, 2), rateLimitWait(30, 3)}, wantRequests: 3,
		},
		{
			name:      "server error, then secondary rate limit",
			responses: []http.HandlerFunc{answer(http.StatusInternalServerError), answer(http.StatusTooManyRequests, "Retry-After", "30"), releaseV1},
			wantWaits: []Wait{waitFor("GitHub answered 500 Internal Server Error", 1)[0], rateLimitWait(30, 3)}, wantRequests: 3,
		},
		{
			name:      "secondary rate limit without Retry-After",
			responses: []http.HandlerFunc{answer(http.StatusTooManyRequests), releaseV1},
			wantErr:   "secondary rate limit exceeded; retry after", wantRequests: 1,
		},
		{
			name:      "primary rate limit about to reset",
			responses: []http.HandlerFunc{answer(http.StatusForbidden, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetSoon), releaseV1},
			wantErr:   "rate limit exceeded; resets at", wantRequests: 1,
		},
		{
			name:      "Retry-After with no requests left",
			responses: []http.HandlerFunc{answer(http.StatusTooManyRequests, "Retry-After", "30", "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", resetSoon), releaseV1},
			wantErr:   "rate limit exceeded", wantRequests: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var requests atomic.Int32
			srv := httptest.NewServer(inTurn(&requests, tt.responses...))
			defer srv.Close()
			if tt.refused {
				srv.Close()
			}

			httpClient := srv.Client()
			httpClient.Timeout = 300 * time.Millisecond
			client := NewClientWithHTTP(httpClient, srv.URL)
			waits := recordWaits(t, client)
			got, err := client.GetLatestRelease("owner", "repo")
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("GetLatestRelease() error: %v", err)
			case tt.wantErr == "" && got.TagName != "v1.0.0":
				t.Errorf("GetLatestRelease().TagName = %q, want v1.0.0", got.TagName)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("GetLatestRelease() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if !slices.Equal(*waits, tt.wantWaits) {
				t.Errorf("Waits = %+v, want %+v", *waits, tt.wantWaits)
			}
			if got := requests.Load(); got != tt.wantRequests {
				t.Errorf("server got %d requests, want %d", got, tt.wantRequests)
			}
		})
	}
}

// assetBytes is the Asset a download test serves.
const assetBytes = "#!/bin/sh\necho the whole asset\n"

// serveAsset answers with all of assetBytes.
func serveAsset(w http.ResponseWriter, _ *http.Request) {
	_, _ = io.WriteString(w, assetBytes)
}

// serveHalfAsset sends the first half of assetBytes and drops the connection
// before the rest.
func serveHalfAsset(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", strconv.Itoa(len(assetBytes)))
	_, _ = io.WriteString(w, assetBytes[:len(assetBytes)/2])
}

// stallHalfway sends the first half of assetBytes, then nothing more until
// the client gives up.
func stallHalfway(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Length", strconv.Itoa(len(assetBytes)))
	_, _ = io.WriteString(w, assetBytes[:len(assetBytes)/2])
	w.(http.Flusher).Flush()
	hang(w, r)
}

func TestClient_RetriesDownloads(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		responses []http.HandlerFunc
		// wantErr is part of the error, or empty when the Asset is
		// downloaded.
		wantErr      string
		wantWaits    []Wait
		wantRequests int32
	}{
		{
			name:      "connection dropped partway",
			responses: []http.HandlerFunc{serveHalfAsset, serveAsset},
			wantWaits: waitFor("The connection to GitHub dropped", 1), wantRequests: 2,
		},
		{
			name:      "stalled partway",
			responses: []http.HandlerFunc{stallHalfway, serveAsset},
			wantWaits: waitFor("The download stalled", 1), wantRequests: 2,
		},
		{
			name:      "server error once",
			responses: []http.HandlerFunc{answer(http.StatusBadGateway), serveAsset},
			wantWaits: waitFor("GitHub answered 502 Bad Gateway", 1), wantRequests: 2,
		},
		{
			name:      "server error every time",
			responses: []http.HandlerFunc{answer(http.StatusServiceUnavailable)},
			wantErr:   "download returned status 503", wantWaits: waitFor("GitHub answered 503 Service Unavailable", 2), wantRequests: 3,
		},
		{
			name:      "secondary rate limit asking for 30 seconds",
			responses: []http.HandlerFunc{answer(http.StatusTooManyRequests, "Retry-After", "30"), serveAsset},
			wantWaits: []Wait{rateLimitWait(30, 2)}, wantRequests: 2,
		},
		{
			name:      "not found",
			responses: []http.HandlerFunc{answer(http.StatusNotFound), serveAsset},
			wantErr:   "download returned status 404", wantRequests: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var requests atomic.Int32
			var ranged atomic.Bool
			respond := inTurn(&requests, tt.responses...)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "" {
					ranged.Store(true)
				}
				respond(w, r)
			}))
			defer srv.Close()

			client := NewClientWithHTTP(srv.Client(), srv.URL)
			client.downloadStallTimeout = 200 * time.Millisecond
			waits := recordWaits(t, client)
			dest := filepath.Join(t.TempDir(), "asset")
			n, err := client.DownloadAsset(Asset{DownloadURL: srv.URL + "/download/asset"}, dest)
			got, readErr := os.ReadFile(dest)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("DownloadAsset() error: %v", err)
			case tt.wantErr == "" && (string(got) != assetBytes || n != int64(len(assetBytes))):
				t.Errorf("DownloadAsset() = %d bytes, file %q (%v); want %d bytes, file %q", n, got, readErr, len(assetBytes), assetBytes)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("DownloadAsset() error = %v, want it to contain %q", err, tt.wantErr)
			case tt.wantErr != "" && !errors.Is(readErr, fs.ErrNotExist):
				t.Errorf("failed download left %s (read err: %v)", dest, readErr)
			}
			if !slices.Equal(*waits, tt.wantWaits) {
				t.Errorf("Waits = %+v, want %+v", *waits, tt.wantWaits)
			}
			if got := requests.Load(); got != tt.wantRequests {
				t.Errorf("server got %d requests, want %d", got, tt.wantRequests)
			}
			if ranged.Load() {
				t.Error("a request asked for a Range, want each attempt to start from the beginning")
			}
		})
	}
}
