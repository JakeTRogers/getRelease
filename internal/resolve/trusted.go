package resolve

import (
	"fmt"
	"strings"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
)

// ParseTrustedOwner parses a trustedOwners entry: "owner" (an owner on
// github.com) or "host/owner". The returned Host is normalized. A malformed
// entry is an ErrInvalidTrustedOwner naming the entry and the reason.
func ParseTrustedOwner(entry string) (TrustedOwner, error) {
	invalid := func(reason any) error {
		return fmt.Errorf("%w %q: %v", ErrInvalidTrustedOwner, entry, reason)
	}
	host, owner := "", entry
	if before, after, found := strings.Cut(entry, "/"); found {
		if strings.Contains(after, "/") {
			return TrustedOwner{}, invalid("want owner or host/owner")
		}
		if strings.TrimSpace(before) == "" {
			return TrustedOwner{}, invalid("empty host")
		}
		host, owner = before, after
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return TrustedOwner{}, invalid("empty owner")
	}
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		return TrustedOwner{}, invalid(err)
	}
	return TrustedOwner{Host: normalized, Owner: owner}, nil
}

// matches reports whether o names the same owner on the same Host as other.
// Hosts and owners compare case-insensitively.
func (o TrustedOwner) matches(other TrustedOwner) bool {
	host, err := github.NormalizeHost(o.Host)
	if err != nil {
		return false
	}
	return host == other.Host && strings.EqualFold(o.Owner, other.Owner)
}

// String returns o in trustedOwners entry form: the bare owner for
// github.com, host/owner for any other Host.
func (o TrustedOwner) String() string {
	if o.Host == "" || o.Host == github.DefaultHost {
		return o.Owner
	}
	return o.Host + "/" + o.Owner
}
