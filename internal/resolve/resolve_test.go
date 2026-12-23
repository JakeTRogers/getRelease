package resolve

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/github/githubtest"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
)

var testNow = time.Date(2026, time.July, 1, 12, 0, 0, 0, time.UTC)

func daysAgo(days int) time.Time {
	return testNow.Add(-time.Duration(days) * 24 * time.Hour)
}

// resolver returns a Resolver under pol, and the GitHub it asks, on which
// cli/tool has releases, most recent first. The client is for github.com
// whatever Host a test resolves for: to a Resolver, the Host only says who is a
// Trusted owner.
func resolver(t *testing.T, pol Policy, releases []github.Release) (Resolver, *githubtest.GitHub) {
	t.Helper()
	gh := &githubtest.GitHub{Releases: map[string][]github.Release{"cli/tool": releases}}
	client, err := gh.Client(github.DefaultHost)
	if err != nil {
		t.Fatal(err)
	}
	return New(client, pol), gh
}

func policy(days int, trusted ...TrustedOwner) Policy {
	return Policy{Days: days, TrustedOwners: trusted, Now: func() time.Time { return testNow }}
}

func tagOf(rel *github.Release) string {
	if rel == nil {
		return ""
	}
	return rel.TagName
}

func TestResolverLatest(t *testing.T) {
	t.Parallel()

	fresh := github.Release{TagName: "v1.4.0", PublishedAt: daysAgo(2)}
	old := github.Release{TagName: "v1.3.2", PublishedAt: daysAgo(30)}

	tests := []struct {
		name   string
		host   string
		policy Policy
		// releases are cli/tool's Releases, most recent first.
		releases     []github.Release
		wantTag      string
		wantFallback *Skipped
		wantErr      error
		// wantList is how often GitHub is asked for the list of Releases.
		wantList int
	}{
		{
			name:     "latest eligible",
			policy:   policy(10),
			releases: []github.Release{old},
			wantTag:  "v1.3.2",
		},
		{
			name:   "latest too young falls back to newest eligible",
			policy: policy(10),
			releases: []github.Release{
				fresh,
				{TagName: "v1.4.0-rc1", PublishedAt: daysAgo(20), Prerelease: true},
				{TagName: "v1.3.9", PublishedAt: daysAgo(20), Draft: true},
				{TagName: "v1.3.5"}, // no published date: age unverifiable
				old,
				{TagName: "v1.3.0", PublishedAt: daysAgo(40)},
			},
			wantTag:      "v1.3.2",
			wantFallback: &Skipped{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10},
			wantList:     1,
		},
		{
			name:     "cooldown disabled installs fresh latest",
			policy:   policy(0),
			releases: []github.Release{fresh, old},
			wantTag:  "v1.4.0",
		},
		{
			name:     "trusted owner on same host installs fresh latest",
			host:     "acme.ghe.com",
			policy:   policy(10, TrustedOwner{Host: "acme.ghe.com", Owner: "CLI"}),
			releases: []github.Release{fresh, old},
			wantTag:  "v1.4.0",
		},
		{
			name:     "trusted owner on github.com matches empty host",
			policy:   policy(10, TrustedOwner{Host: "github.com", Owner: "cli"}),
			releases: []github.Release{fresh, old},
			wantTag:  "v1.4.0",
		},
		{
			name:         "trusted owner on another host keeps the cooldown",
			host:         "acme.ghe.com",
			policy:       policy(10, TrustedOwner{Host: "github.com", Owner: "cli"}),
			releases:     []github.Release{fresh, old},
			wantTag:      "v1.3.2",
			wantFallback: &Skipped{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10},
			wantList:     1,
		},
		{
			name:         "unsupported host keeps the cooldown",
			host:         "example.com",
			policy:       policy(10, TrustedOwner{Host: "github.com", Owner: "cli"}),
			releases:     []github.Release{fresh, old},
			wantTag:      "v1.3.2",
			wantFallback: &Skipped{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10},
			wantList:     1,
		},
		{
			name:     "no eligible release",
			policy:   policy(10),
			releases: []github.Release{fresh},
			wantErr:  ErrNoEligibleRelease,
			wantList: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, gh := resolver(t, tt.policy, tt.releases)
			got, err := r.Latest(tt.host, "cli", "tool")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Latest() error = %v, want %v", err, tt.wantErr)
			}
			if tagOf(got.Release) != tt.wantTag {
				t.Fatalf("Latest() release = %q, want %q", tagOf(got.Release), tt.wantTag)
			}
			if !equalSkipped(got.Fallback, tt.wantFallback) {
				t.Fatalf("Latest() fallback = %+v, want %+v", got.Fallback, tt.wantFallback)
			}
			want := []string{"latest cli/tool"}
			for range tt.wantList {
				want = append(want, "list cli/tool")
			}
			if !slices.Equal(gh.Requests, want) {
				t.Fatalf("GitHub was asked %q, want %q", gh.Requests, want)
			}
		})
	}
}

func equalSkipped(a, b *Skipped) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func TestParseTrustedOwner(t *testing.T) {
	t.Parallel()

	tests := []struct {
		entry   string
		want    TrustedOwner
		wantErr bool
	}{
		{entry: "JakeTRogers", want: TrustedOwner{Host: "github.com", Owner: "JakeTRogers"}},
		{entry: " cli ", want: TrustedOwner{Host: "github.com", Owner: "cli"}},
		{entry: "github.com/JakeTRogers", want: TrustedOwner{Host: "github.com", Owner: "JakeTRogers"}},
		{entry: "GITHUB.COM/jaketrogers", want: TrustedOwner{Host: "github.com", Owner: "jaketrogers"}},
		{entry: "www.github.com/JakeTRogers", want: TrustedOwner{Host: "github.com", Owner: "JakeTRogers"}},
		{entry: "ACME.ghe.com/acme", want: TrustedOwner{Host: "acme.ghe.com", Owner: "acme"}},
		{entry: "a/b/c", wantErr: true},
		{entry: "/owner", wantErr: true},
		{entry: "acme.ghe.com/", wantErr: true},
		{entry: "  ", wantErr: true},
		{entry: "example.com/owner", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.entry, func(t *testing.T) {
			t.Parallel()

			got, err := ParseTrustedOwner(tt.entry)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidTrustedOwner) {
					t.Fatalf("ParseTrustedOwner(%q) error = %v, want %v", tt.entry, err, ErrInvalidTrustedOwner)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("ParseTrustedOwner(%q) = %+v, %v; want %+v", tt.entry, got, err, tt.want)
			}
		})
	}
}

func TestNewPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		days     int
		trusted  []TrustedOwner
		wantDays int
	}{
		{name: "days as given", days: 10, wantDays: 10},
		{name: "zero disables", days: 0, wantDays: 0},
		{name: "negative days clamp to zero", days: -5, wantDays: 0},
		{
			name:     "Trusted owners as given",
			days:     10,
			trusted:  []TrustedOwner{{Host: "github.com", Owner: "cli"}, {Host: "acme.ghe.com", Owner: "acme"}},
			wantDays: 10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := NewPolicy(tt.days, tt.trusted, func() time.Time { return testNow })
			if got.Days != tt.wantDays {
				t.Fatalf("NewPolicy() days = %d, want %d", got.Days, tt.wantDays)
			}
			if !slices.Equal(got.TrustedOwners, tt.trusted) {
				t.Fatalf("NewPolicy() trusted owners = %+v, want %+v", got.TrustedOwners, tt.trusted)
			}
			if got.Now == nil || !got.Now().Equal(testNow) {
				t.Fatal("NewPolicy() clock is not the one it was given")
			}
		})
	}
}

func TestResolverTag(t *testing.T) {
	t.Parallel()

	fresh := github.Release{TagName: "v1.4.0", PublishedAt: daysAgo(2)}
	old := github.Release{TagName: "v1.3.2", PublishedAt: daysAgo(30)}
	undated := github.Release{TagName: "v1.3.5"}
	future := github.Release{TagName: "v1.5.0", PublishedAt: testNow.Add(48 * time.Hour)}

	tests := []struct {
		name    string
		host    string
		policy  Policy
		tag     string
		wantTag string
		wantErr *TooYoungError
	}{
		{name: "eligible tag", policy: policy(10), tag: "v1.3.2", wantTag: "v1.3.2"},
		{name: "tag inside cooldown fails without fallback", policy: policy(10), tag: "v1.4.0", wantErr: &TooYoungError{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10, TrustEntry: "cli"}},
		{name: "ghe tag hint names host/owner entry", host: "ACME.ghe.com", policy: policy(10), tag: "v1.4.0", wantErr: &TooYoungError{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10, TrustEntry: "acme.ghe.com/cli"}},
		{name: "tag without published date fails", policy: policy(10), tag: "v1.3.5", wantErr: &TooYoungError{Tag: "v1.3.5", CooldownDays: 10, Undated: true, TrustEntry: "cli"}},
		{name: "tag published in the future fails", policy: policy(10), tag: "v1.5.0", wantErr: &TooYoungError{Tag: "v1.5.0", CooldownDays: 10, TrustEntry: "cli"}},
		{name: "cooldown disabled allows fresh tag", policy: policy(0), tag: "v1.4.0", wantTag: "v1.4.0"},
		{name: "trusted owner allows fresh tag", policy: policy(10, TrustedOwner{Host: "github.com", Owner: "cli"}), tag: "v1.4.0", wantTag: "v1.4.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, gh := resolver(t, tt.policy, []github.Release{future, fresh, undated, old})
			got, err := r.Tag(tt.host, "cli", "tool", tt.tag)
			if tt.wantErr != nil {
				var tooYoung *TooYoungError
				if !errors.As(err, &tooYoung) || *tooYoung != *tt.wantErr {
					t.Fatalf("Tag() error = %#v, want %#v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("Tag() error: %v", err)
			}
			if tagOf(got.Release) != tt.wantTag || got.Fallback != nil {
				t.Fatalf("Tag() = %q (fallback %+v), want %q without fallback", tagOf(got.Release), got.Fallback, tt.wantTag)
			}
			if want := []string{"tag " + tt.tag + " cli/tool"}; !slices.Equal(gh.Requests, want) {
				t.Fatalf("GitHub was asked %q, want only %q: a requested tag never falls back", gh.Requests, want)
			}
		})
	}
}

func TestPolicyCheckAsset(t *testing.T) {
	t.Parallel()

	rel := &github.Release{TagName: "v1.0.0", PublishedAt: daysAgo(60)}
	tests := []struct {
		name    string
		host    string
		policy  Policy
		asset   github.Asset
		wantErr bool
	}{
		{name: "asset younger than cooldown after publish", policy: policy(10), asset: github.Asset{Name: "tool.tar.gz", UpdatedAt: daysAgo(1)}, wantErr: true},
		{name: "created-at used when updated-at missing", policy: policy(10), asset: github.Asset{Name: "tool.tar.gz", CreatedAt: daysAgo(1)}, wantErr: true},
		{name: "asset updated long ago", policy: policy(10), asset: github.Asset{Name: "tool.tar.gz", UpdatedAt: daysAgo(50)}},
		{name: "asset without timestamps", policy: policy(10), asset: github.Asset{Name: "tool.tar.gz"}},
		{name: "asset older than release", policy: policy(10), asset: github.Asset{Name: "tool.tar.gz", UpdatedAt: daysAgo(70)}},
		{name: "cooldown disabled", policy: policy(0), asset: github.Asset{Name: "tool.tar.gz", UpdatedAt: daysAgo(1)}},
		{name: "trusted owner on same host", host: "acme.ghe.com", policy: policy(10, TrustedOwner{Host: "acme.ghe.com", Owner: "cli"}), asset: github.Asset{Name: "tool.tar.gz", UpdatedAt: daysAgo(1)}},
		{name: "trusted owner on another host", host: "acme.ghe.com", policy: policy(10, TrustedOwner{Host: "github.com", Owner: "cli"}), asset: github.Asset{Name: "tool.tar.gz", UpdatedAt: daysAgo(1)}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.policy.CheckAsset(tt.host, "cli", rel, tt.asset)
			if errors.Is(err, ErrAssetReuploaded) != tt.wantErr || (!tt.wantErr && err != nil) {
				t.Fatalf("CheckAsset() error = %v, want refusal %v", err, tt.wantErr)
			}
		})
	}
}

type upgradeCase struct {
	name    string
	host    string
	policy  Policy
	current string
	pin     history.PinLevel
	// releases are cli/tool's Releases, most recent first.
	releases      []github.Release
	wantTag       string
	wantFallback  *Skipped
	wantUnchanged *Unchanged
	wantErr       error
	// wantList is how often GitHub is asked for the list of Releases.
	wantList int
}

func runUpgradeCases(t *testing.T, tests []upgradeCase) {
	t.Helper()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r, gh := resolver(t, tt.policy, tt.releases)
			pkg := history.Package{Host: tt.host, Owner: "cli", Repo: "tool", Tag: tt.current, PinLevel: tt.pin}
			got, err := r.Upgrade(pkg)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Upgrade() error = %v, want %v", err, tt.wantErr)
			}
			if tagOf(got.Release) != tt.wantTag {
				t.Fatalf("Upgrade() release = %q, want %q", tagOf(got.Release), tt.wantTag)
			}
			if !equalSkipped(got.Fallback, tt.wantFallback) {
				t.Fatalf("Upgrade() fallback = %+v, want %+v", got.Fallback, tt.wantFallback)
			}
			if !equalUnchanged(got.Unchanged, tt.wantUnchanged) {
				t.Fatalf("Upgrade() unchanged = %+v, want %+v", got.Unchanged, tt.wantUnchanged)
			}
			var want []string
			if tt.pin == history.PinNone {
				want = append(want, "latest cli/tool")
			}
			for range tt.wantList {
				want = append(want, "list cli/tool")
			}
			if !slices.Equal(gh.Requests, want) {
				t.Fatalf("GitHub was asked %q, want %q", gh.Requests, want)
			}
		})
	}
}

func equalUnchanged(a, b *Unchanged) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func rel(tag string, ageDays int) github.Release {
	return github.Release{TagName: tag, PublishedAt: daysAgo(ageDays)}
}

func TestResolverUpgradeUnpinned(t *testing.T) {
	t.Parallel()

	runUpgradeCases(t, []upgradeCase{
		{
			name: "already newest", policy: policy(10), current: "v1.3.2",
			releases:      []github.Release{rel("v1.3.2", 30)},
			wantUnchanged: &Unchanged{Reason: AlreadyLatest, Latest: "v1.3.2"},
		},
		{
			name: "eligible latest upgrades", policy: policy(10), current: "v1.2.0",
			releases: []github.Release{rel("v1.3.2", 30)},
			wantTag:  "v1.3.2",
		},
		{
			name: "installed prerelease newer than latest is not downgraded", policy: policy(0), current: "v0.75.0-rc1",
			releases:      []github.Release{rel("v0.74.4", 30)},
			wantUnchanged: &Unchanged{Reason: NewerThanLatest, Latest: "v0.74.4"},
		},
		{
			name: "smaller numeric prerelease is not a downgrade target", policy: policy(0), current: "v1.0.0-100000000000000000000",
			releases:      []github.Release{rel("v1.0.0-90000000000000000000", 30)},
			wantUnchanged: &Unchanged{Reason: NewerThanLatest, Latest: "v1.0.0-90000000000000000000"},
		},
		{
			name: "release of installed prerelease upgrades", policy: policy(0), current: "v1.0.0-rc.1",
			releases: []github.Release{rel("v1.0.0", 30)},
			wantTag:  "v1.0.0",
		},
		{
			name: "non-semver installed tag upgrades", policy: policy(0), current: "nightly",
			releases: []github.Release{rel("v1.0.0", 30)},
			wantTag:  "v1.0.0",
		},
		{
			name: "latest too young falls back", policy: policy(10), current: "v1.2.0",
			releases:     []github.Release{rel("v1.4.0", 2), rel("v1.3.2", 30)},
			wantTag:      "v1.3.2",
			wantFallback: &Skipped{Tag: "v1.4.0", AgeDays: 2, CooldownDays: 10},
			wantList:     1,
		},
		{
			name: "fallback equal to current is unchanged", policy: policy(10), current: "v1.3.2",
			releases:      []github.Release{rel("v1.4.0", 2), rel("v1.3.2", 30)},
			wantUnchanged: &Unchanged{Reason: NewestEligible, Latest: "v1.4.0", CooldownDays: 10, BlockedByCooldown: 1},
			wantList:      1,
		},
		{
			name: "newest eligible counts every newer release inside cooldown", policy: policy(10), current: "v1.3.2",
			releases: []github.Release{
				rel("v1.5.0", 1),
				{TagName: "v1.5.0-rc.1", PublishedAt: daysAgo(3), Prerelease: true},
				{TagName: "v1.4.1", PublishedAt: daysAgo(2), Draft: true},
				rel("v1.4.0", 2),
				rel("v1.3.2", 30),
			},
			wantUnchanged: &Unchanged{Reason: NewestEligible, Latest: "v1.5.0", CooldownDays: 10, BlockedByCooldown: 2},
			wantList:      1,
		},
		{
			name: "fallback older than current is unchanged, not a downgrade", policy: policy(10), current: "v1.3.5",
			releases:      []github.Release{rel("v1.4.0", 2), rel("v1.3.5", 3), rel("v1.3.2", 30)},
			wantUnchanged: &Unchanged{Reason: NewestEligible, Latest: "v1.4.0", CooldownDays: 10, BlockedByCooldown: 1},
			wantList:      1,
		},
		{
			name: "non-semver fallback published before current is unchanged", policy: policy(10), current: "build-2026-07-03",
			releases:      []github.Release{rel("build-2026-07-04", 1), rel("build-2026-07-03", 2), rel("build-2026-06-20", 15)},
			wantUnchanged: &Unchanged{Reason: NewestEligible, Latest: "build-2026-07-04", CooldownDays: 10, BlockedByCooldown: 1},
			wantList:      1,
		},
		{
			name: "non-semver fallback published after current upgrades", policy: policy(10), current: "build-2026-06-20",
			releases:     []github.Release{rel("build-2026-07-04", 1), rel("build-2026-07-03", 12), rel("build-2026-06-20", 15)},
			wantTag:      "build-2026-07-03",
			wantFallback: &Skipped{Tag: "build-2026-07-04", AgeDays: 1, CooldownDays: 10},
			wantList:     1,
		},
		{
			name: "current not among recent releases is superseded by fallback", policy: policy(10), current: "build-2025-01-01",
			releases:     []github.Release{rel("build-2026-07-04", 1), rel("build-2026-06-20", 15)},
			wantTag:      "build-2026-06-20",
			wantFallback: &Skipped{Tag: "build-2026-07-04", AgeDays: 1, CooldownDays: 10},
			wantList:     1,
		},
		{
			name: "non-semver fallback before semver current uses publish order", policy: policy(10), current: "v1.4.0",
			releases:      []github.Release{rel("build-2026-07-04", 1), rel("v1.4.0", 3), rel("build-2026-06-20", 15)},
			wantUnchanged: &Unchanged{Reason: NewestEligible, Latest: "build-2026-07-04", CooldownDays: 10, BlockedByCooldown: 1},
			wantList:      1,
		},
		{
			name: "no eligible release", policy: policy(10), current: "v1.2.0",
			releases: []github.Release{rel("v1.4.0", 2)},
			wantErr:  ErrNoEligibleRelease,
			wantList: 1,
		},
		{
			name: "trusted owner on its host upgrades to fresh latest", host: "acme.ghe.com", policy: policy(10, TrustedOwner{Host: "acme.ghe.com", Owner: "cli"}), current: "v1.2.0",
			releases: []github.Release{rel("v1.4.0", 2)},
			wantTag:  "v1.4.0",
		},
	})
}

func TestResolverUpgradePinned(t *testing.T) {
	t.Parallel()

	line := []github.Release{
		rel("v2.0.0", 30),
		rel("v1.3.0", 30),
		{TagName: "v1.2.9", PublishedAt: daysAgo(30), Draft: true},
		{TagName: "v1.2.8-rc.1", PublishedAt: daysAgo(30), Prerelease: true},
		rel("nightly", 30),
		rel("v1.2.7", 30),
		rel("v1.2.5", 30),
		rel("v1.2.3", 60),
		rel("v1.2.1", 90),
	}

	runUpgradeCases(t, []upgradeCase{
		{
			name: "patch pin stays at its release without asking GitHub", policy: policy(10), current: "latest", pin: history.PinPatch,
			wantUnchanged: &Unchanged{Reason: Pinned},
		},
		{
			name: "minor pin takes newest patch release", policy: policy(10), current: "v1.2.3", pin: history.PinMinor,
			releases: line, wantTag: "v1.2.7", wantList: 1,
		},
		{
			name: "major pin takes newest minor release", policy: policy(10), current: "v1.2.3", pin: history.PinMajor,
			releases: line, wantTag: "v1.3.0", wantList: 1,
		},
		{
			name: "minor pin with nothing newer is unchanged", policy: policy(10), current: "v1.2.7", pin: history.PinMinor,
			releases: line, wantUnchanged: &Unchanged{Reason: NoNewerAllowed}, wantList: 1,
		},
		{
			name: "minor pin search blocked by cooldown reports the count", policy: policy(10), current: "v1.2.3", pin: history.PinMinor,
			releases:      []github.Release{rel("v1.3.0", 1), rel("v1.2.5", 1), rel("v1.2.4", 2), rel("nightly", 1), rel("v1.2.3", 30)},
			wantUnchanged: &Unchanged{Reason: NoNewerAllowed, BlockedByCooldown: 2, CooldownDays: 10},
			wantList:      1,
		},
		{
			name: "minor pin with only a fresh release outside the pin is not blocked by cooldown", policy: policy(10), current: "v1.2.3", pin: history.PinMinor,
			releases:      []github.Release{rel("v2.0.0", 1), rel("v1.3.0", 1), rel("v1.2.2", 1), rel("v1.2.3", 30)},
			wantUnchanged: &Unchanged{Reason: NoNewerAllowed},
			wantList:      1,
		},
		{
			name: "minor pin skips releases inside cooldown", policy: policy(10), current: "v1.2.3", pin: history.PinMinor,
			releases: []github.Release{rel("v1.2.7", 1), rel("v1.2.5", 30), rel("v1.2.3", 60)},
			wantTag:  "v1.2.5",
			wantList: 1,
		},
		{
			name: "minor pin of non-semver tag fails before listing", policy: policy(10), current: "latest", pin: history.PinMinor,
			wantErr: ErrInvalidPinnedTag,
		},
		{
			name: "major pin of non-semver tag fails before listing", policy: policy(10), current: "latest", pin: history.PinMajor,
			wantErr: ErrInvalidPinnedTag,
		},
		{
			name: "unsupported pin level", policy: policy(10), current: "v1.2.3", pin: history.PinLevel("bogus"),
			wantErr: ErrUnsupportedPinLevel,
		},
	})
}

// TestResolverSearchesTheMostRecentReleases checks how far back Release
// resolution looks for a Release that passes the Cooldown, whatever it is
// resolving for: it finds the 100th most recent, and not the 101st.
func TestResolverSearchesTheMostRecentReleases(t *testing.T) {
	t.Parallel()

	unpinned := history.Package{Owner: "cli", Repo: "tool", Tag: "v1.0.0"}
	pinned := unpinned
	pinned.PinLevel = history.PinMinor
	tests := []struct {
		name    string
		resolve func(r Resolver) (Resolution, error)
	}{
		{name: "Fallback release of an Install", resolve: func(r Resolver) (Resolution, error) { return r.Latest("", "cli", "tool") }},
		{name: "Fallback release of an Upgrade", resolve: func(r Resolver) (Resolution, error) { return r.Upgrade(unpinned) }},
		{name: "Upgrade within a Pin level", resolve: func(r Resolver) (Resolution, error) { return r.Upgrade(pinned) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for count, wantTag := range map[int]string{100: "v1.0.1", 101: ""} {
				// Only the last of them, v1.0.1, passes the Cooldown.
				releases := make([]github.Release, count)
				for i := range releases {
					releases[i] = rel(fmt.Sprintf("v1.0.%d", count-i), 1)
				}
				releases[count-1].PublishedAt = daysAgo(30)

				r, _ := resolver(t, policy(10), releases)
				got, err := tt.resolve(r)
				if tagOf(got.Release) != wantTag {
					t.Errorf("with the last of %d Releases old enough: %q (error %v), want %q", count, tagOf(got.Release), err, wantTag)
				}
			}
		})
	}
}
