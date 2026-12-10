package resolve

import (
	"errors"
	"strings"

	"github.com/JakeTRogers/getRelease/internal/github"
)

// ParseTrustedOwner parses a trustedOwners entry: "owner" (an owner on
// github.com) or "host/owner". The returned Host is normalized.
func ParseTrustedOwner(entry string) (TrustedOwner, error) {
	host, owner := "", entry
	if before, after, found := strings.Cut(entry, "/"); found {
		if strings.Contains(after, "/") {
			return TrustedOwner{}, errors.New("want owner or host/owner")
		}
		if strings.TrimSpace(before) == "" {
			return TrustedOwner{}, errors.New("empty host")
		}
		host, owner = before, after
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return TrustedOwner{}, errors.New("empty owner")
	}
	normalized, err := github.NormalizeHost(host)
	if err != nil {
		return TrustedOwner{}, err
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
