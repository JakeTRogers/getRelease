package packages

import (
	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/pipeline"
)

// EventKind says what an Event reports.
type EventKind int

const (
	// EventStarted: the Install or Upgrade of Owner/Repo on Host begins.
	// From is the tag of the Release its Package is at, and RequestedTag the
	// tag an Install asked for.
	EventStarted EventKind = iota + 1
	// EventPinLevel: the Package's PinLevel limits Release resolution to
	// PinRange.
	EventPinLevel
	// EventRelease: Release resolution chose Release for Owner/Repo on Host,
	// in GitHub's spelling, so it is now known that there is something to
	// install. RequestedTag is the tag an Install asked for, and Skipped is
	// set when Release is a Fallback release.
	EventRelease
	// EventAsset: Asset is chosen, in the way AssetChoice says. Rosetta is
	// set when it is built for amd64 and runs under Rosetta 2 on a Mac with
	// Apple silicon.
	EventAsset
	// EventDownloading: the download of Asset is about to start.
	EventDownloading
	// EventDownloaded: Asset is downloaded to Path, Size bytes. Unchecked is
	// set when GitHub reports no Digest for Asset, so that the download is
	// not checked against one.
	EventDownloaded
	// EventExtracted: Asset is extracted into Path.
	EventExtracted
	// EventInstalling: Binary is about to be installed at its install path.
	EventInstalling
	// EventRemoved: the download directory Path is removed.
	EventRemoved
	// EventFinished: the Install or Upgrade is over, with Outcome. It is the
	// last event about a Package; a cancelled prompt ends the run without it.
	EventFinished
)

// AssetChoice says how the Asset was chosen. Its values are the install
// pipeline's, which converts to it.
type AssetChoice int

const (
	// OnlyMatch: one Asset matched the platform.
	OnlyMatch = AssetChoice(pipeline.OnlyMatch)
	// Preferred: several matched and one ranked above the others.
	Preferred = AssetChoice(pipeline.Preferred)
	// PatternMatch: the Asset pattern chose this Asset: a given one matched
	// it alone, or a derived one settled a tie for it.
	PatternMatch = AssetChoice(pipeline.PatternMatch)
	// Prompted: the user picked among equally good matches.
	Prompted = AssetChoice(pipeline.Prompted)
)

// Event is one thing that happened during an Install or Upgrade, reported
// as it happens. Only the fields its Kind names are set.
type Event struct {
	Kind         EventKind
	Host         string
	Owner        string
	Repo         string
	From         string
	RequestedTag string
	PinLevel     history.PinLevel
	// PinRange describes the Releases PinLevel allows from the Package's
	// current Release, as a history.PinRange does: "within v1.4.x".
	PinRange    string
	Release     *github.Release
	Skipped     *Skipped
	Asset       github.Asset
	AssetChoice AssetChoice
	Rosetta     bool
	// AssetPattern is the glob of the Asset pattern that chose Asset, when
	// AssetChoice is PatternMatch.
	AssetPattern string
	Unchecked    bool
	Path         string
	Size         int64
	Binary       history.Binary
	Outcome      Outcome
}

// Label names the repository an EventStarted or EventRelease is about, as
// Outcome.Label does.
func (e Event) Label() string {
	return history.PackageLabel(e.Host, e.Owner, e.Repo)
}

// stepEvent translates a step of the install pipeline into an Event.
func stepEvent(s pipeline.Step) (Event, bool) {
	switch s.Kind {
	case pipeline.StepAsset:
		return Event{Kind: EventAsset, Asset: s.Asset, AssetChoice: AssetChoice(s.AssetChoice), Rosetta: s.Rosetta, AssetPattern: s.AssetPattern}, true
	case pipeline.StepDownloading:
		return Event{Kind: EventDownloading, Asset: s.Asset}, true
	case pipeline.StepDownloaded:
		return Event{Kind: EventDownloaded, Asset: s.Asset, Path: s.Path, Size: s.Size, Unchecked: s.Unchecked}, true
	case pipeline.StepExtracted:
		return Event{Kind: EventExtracted, Asset: s.Asset, Path: s.Path}, true
	case pipeline.StepInstalling:
		return Event{Kind: EventInstalling, Binary: s.Binary}, true
	case pipeline.StepRemoved:
		return Event{Kind: EventRemoved, Path: s.Path}, true
	default:
		return Event{}, false
	}
}
