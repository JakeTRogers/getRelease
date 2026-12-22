// Package pipeline is the install pipeline that install and upgrade share.
// Run chooses the Asset, checks it against the Digest History recorded for it
// and against the Cooldown, downloads it into a work directory, checks the
// download against the Asset's Digest, extracts it, finds its Binaries,
// installs them, records the install in History and removes the download.
// Install and upgrade differ only in how the Binaries are chosen: a new
// install takes those its globs match, or asks, and uses the Install-as name
// it was given; an upgrade replaces the Binaries recorded for its Package.
// Run writes no output: it reports each step to Progress as it happens, and
// returns a Result.
package pipeline

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/JakeTRogers/getRelease/v2/internal/github"
	"github.com/JakeTRogers/getRelease/v2/internal/history"
	"github.com/JakeTRogers/getRelease/v2/internal/install"
	"github.com/JakeTRogers/getRelease/v2/internal/platform"
	"github.com/JakeTRogers/getRelease/v2/internal/resolve"
)

// Errors Run returns, wrapped in a message that names the Asset, Binary or
// Release; match them with errors.Is. Run also returns the Release
// resolution module's resolve.ErrAssetReuploaded, and History's
// history.ErrInvalidInstallPath when a Binary recorded for the Package being
// upgraded fails History's check of its install path, so that an upgrade
// could write outside its place.
var (
	// ErrNoMatchingAsset: no Asset of the Release matches the platform.
	ErrNoMatchingAsset = errors.New("no matching assets")
	// ErrNotExecutable: a raw Asset does not look like an executable, so it
	// is not installed as a Binary.
	ErrNotExecutable = errors.New("does not look like an executable")
	// ErrInvalidInstallAs: the requested Install-as name is not a safe
	// basename.
	ErrInvalidInstallAs = errors.New("invalid --install-as value")
	// ErrInvalidAssetPattern: the given Asset pattern is not a well-formed
	// glob.
	ErrInvalidAssetPattern = errors.New("invalid --asset value")
	// ErrInstallAsNeedsOneBinary: an Install-as name was given but more
	// than one Binary was chosen.
	ErrInstallAsNeedsOneBinary = errors.New("--install-as requires exactly one binary to install")
	// ErrInvalidBinaryGlob: a Binary glob is empty or malformed.
	ErrInvalidBinaryGlob = errors.New("invalid --binary glob")
	// ErrNoMatchingBinary: a Binary glob matches no Binary in the Asset.
	ErrNoMatchingBinary = errors.New("no matching binaries")
	// ErrRecordedBinaryMissing: the new Release has no file for a Binary
	// recorded for the Package being upgraded.
	ErrRecordedBinaryMissing = errors.New("missing recorded binaries")
	// ErrDigestMismatch: the download does not have the Digest GitHub
	// reports for its Asset. The download is kept.
	ErrDigestMismatch = errors.New("does not match its Digest")
	// ErrAssetReplaced: GitHub no longer reports the Digest History recorded
	// for the Asset the Package was installed from, so the file was replaced
	// after the Install. Unlike the Cooldown, neither a Cooldown of 0 nor a
	// Trusted owner skips it.
	ErrAssetReplaced = errors.New("was replaced after it was installed")
)

// Client downloads Assets from the Package's Host.
type Client interface {
	DownloadAsset(asset github.Asset, destPath string) (int64, error)
}

// Chooser asks the user to decide what Run cannot.
type Chooser interface {
	// Asset returns the index of the Asset to download among candidates,
	// which match the platform equally well. label names the Package they are
	// for, as history.PackageLabel does.
	Asset(label string, candidates []github.Asset) (int, error)
	// Binaries returns which of found, the Binaries in a new install's
	// Asset, to install.
	Binaries(found []string) ([]string, error)
}

// History is where Run records an Install. RecordInstall returns once the
// Install is persisted.
type History interface {
	RecordInstall(in history.Install) (history.Recorded, error)
}

// Pipeline holds what stays the same for every Package installed in one
// invocation.
type Pipeline struct {
	Installer install.Installer
	Chooser   Chooser
	// History must be loaded before Run is called, so a History that cannot
	// be read stops the run before anything is downloaded.
	History  History
	Cooldown resolve.Policy
	// Now is the clock that names each work directory; nil means the system
	// clock.
	Now func() time.Time
	// DownloadDir holds one work directory per download.
	DownloadDir string
	// InstallDir is the Install directory new Binaries are installed into.
	InstallDir string
	// Formats are the archive formats to prefer, most preferred first.
	Formats []string
	// ExcludePatterns are glob patterns of Asset names never to choose, unless
	// the user gives an Asset pattern that names one.
	ExcludePatterns []string
	// Libc is the C library of the system the Binaries run on. On Linux with
	// musl, an Asset built for glibc is never chosen.
	Libc platform.Libc
	// Rosetta is set when Rosetta 2 is installed, so that a Mac with Apple
	// silicon takes an Asset built for amd64 when no other Asset matches it.
	Rosetta bool
	// KeepDownloads keeps the work directory after a successful install.
	KeepDownloads bool
	// AutoExtract extracts an archive Asset when Until is Downloaded.
	// Installing always extracts.
	AutoExtract bool
	// Progress, when set, is told about each step as it happens, so a
	// caller can show what led up to a prompt, a long download or an
	// installCommand that asks for a password.
	Progress func(Step)
}

// StepKind says which step a Step reports.
type StepKind int

const (
	// StepAsset: the Asset is chosen (Asset, AssetChoice, Rosetta).
	StepAsset StepKind = iota + 1
	// StepDownloading: the download of Asset is about to start.
	StepDownloading
	// StepDownloaded: the Asset is downloaded to Path, Size bytes.
	StepDownloaded
	// StepExtracted: the Asset is extracted into Path.
	StepExtracted
	// StepInstalling: Binary is about to be installed at its install path.
	StepInstalling
	// StepRemoved: the work directory Path is removed.
	StepRemoved
)

// Step is one step of Run, reported to Pipeline.Progress as it happens.
type Step struct {
	Kind        StepKind
	Asset       github.Asset
	AssetChoice AssetChoice
	// Rosetta is set when Asset is built for amd64 and runs under Rosetta 2
	// on a Mac with Apple silicon.
	Rosetta bool
	// AssetPattern is the glob of the Asset pattern that chose Asset, when
	// AssetChoice is PatternMatch.
	AssetPattern string
	Path         string
	Size         int64
	Binary       history.Binary
}

// Until is the last step Run takes.
type Until int

const (
	// Installed runs every step.
	Installed Until = iota
	// Chosen stops once the Asset is chosen and passes the Cooldown, for a
	// dry run.
	Chosen
	// Downloaded stops once the Asset is downloaded and, with AutoExtract,
	// extracted. Nothing is installed or recorded and the download is kept.
	Downloaded
)

// Request is one Package to install from a resolved Release.
type Request struct {
	// Client downloads from the Package's Host.
	Client Client
	// Host is the Package's Host; empty means github.com.
	Host    string
	Owner   string
	Repo    string
	Release *github.Release
	// OS and Arch are the platform the Asset must match.
	OS   string
	Arch string
	// Package is the repository's Package in History, or nil when it has
	// none. Its Asset pattern settles a tie among the Assets that match the
	// platform best, unless AssetPattern is given. When Release is the one it
	// is at and the Asset chosen has the name it recorded, GitHub must still
	// report the Digest it recorded.
	Package *history.Package
	// Upgrade is the Package being upgraded, or nil for a new install. Its
	// recorded Binaries are replaced in place.
	Upgrade *history.Package
	// AssetPattern is a glob the user gave to name the Asset. It stands in
	// for the platform match, and the Package records it as its Asset
	// pattern. Empty chooses by the platform and the Asset pattern of
	// Package; a Package without a given one then records the pattern
	// derived from the Asset chosen.
	AssetPattern string
	// InstallAs is the Install-as name for the one Binary a new install
	// puts on disk; empty derives each name from its Binary. It is ignored
	// unless Until is Installed.
	InstallAs string
	// BinaryGlobs choose, without asking, which Binaries a new install puts
	// on disk: those whose file name in the Asset one of the globs matches,
	// ignoring case. Run fails when a glob matches none. Empty asks the
	// Chooser when there are several. It is ignored unless Until is
	// Installed.
	BinaryGlobs []string
	Until       Until
}

// AssetChoice says how Run chose the Asset.
type AssetChoice int

const (
	// OnlyMatch: one Asset matched the platform.
	OnlyMatch AssetChoice = iota + 1
	// Preferred: several matched and one ranked above the others.
	Preferred
	// PatternMatch: the Asset pattern chose this Asset: a given one matched
	// it alone, or a derived one settled a tie for it.
	PatternMatch
	// Prompted: the Chooser picked among equally good matches.
	Prompted
)

// Result is what Run did. On error it holds the steps taken so far, so the
// caller can say what was left on disk.
type Result struct {
	Asset       github.Asset
	AssetChoice AssetChoice
	// Rosetta reports that Asset is built for amd64 and runs under Rosetta 2
	// on a Mac with Apple silicon, which had no other Asset to take.
	Rosetta bool
	// UnmatchedPattern is the glob of the Package's derived Asset pattern
	// when it does not match Asset; empty otherwise. An Install records the
	// pattern derived from Asset in its place.
	UnmatchedPattern string
	// WorkDir is the directory the Asset was downloaded into.
	WorkDir      string
	DownloadPath string
	DownloadSize int64
	// ExtractDir is where the Asset was extracted, or empty.
	ExtractDir string
	// Binaries are the Binaries installed, as recorded in History.
	Binaries []history.Binary
	// Recorded is History's account of the install.
	Recorded history.Recorded
	// DownloadRemoved reports whether the work directory was removed.
	DownloadRemoved bool
}

// Run installs req's Package from req.Release, stopping after req.Until.
func (p Pipeline) Run(req Request) (Result, error) {
	var result Result
	if req.Upgrade != nil {
		// History is a plain file, so what it records is not trusted.
		for _, bin := range req.Upgrade.Binaries {
			if err := bin.CheckInstallPath(); err != nil {
				return result, err
			}
		}
	}
	if req.InstallAs != "" && req.Until == Installed {
		name, err := platform.ValidateInstallName(req.InstallAs)
		if err != nil {
			return result, fmt.Errorf("%w: %w", ErrInvalidInstallAs, err)
		}
		req.InstallAs = name
	}
	if req.Until == Installed {
		if err := checkBinaryGlobs(req.BinaryGlobs); err != nil {
			return result, err
		}
	}
	pattern := req.assetPattern()
	if pattern.Given {
		if err := platform.CheckGlob(pattern.Glob); err != nil {
			return result, fmt.Errorf("%w %q: %w", ErrInvalidAssetPattern, pattern.Glob, err)
		}
	}

	c, err := p.chooseAsset(req, pattern)
	if err != nil {
		return result, err
	}
	asset := c.asset
	result.Asset, result.AssetChoice, result.Rosetta = asset, c.choice, c.rosetta
	if !pattern.Given && pattern.Glob != "" && !platform.MatchesGlob(asset.Name, pattern.Glob) {
		result.UnmatchedPattern = pattern.Glob
	}
	p.report(Step{Kind: StepAsset, Asset: asset, AssetChoice: c.choice, AssetPattern: c.pattern, Rosetta: result.Rosetta})
	if err := checkRecordedDigest(req.Package, req.Release, asset); err != nil {
		return result, err
	}
	if err := p.Cooldown.CheckAsset(req.Host, req.Owner, req.Release, asset); err != nil {
		return result, err
	}
	if req.Until == Chosen {
		return result, nil
	}

	s, err := stage(req.Client, p.DownloadDir, req.Repo, p.now(), asset, req.Until != Downloaded || p.AutoExtract, p.report)
	result.WorkDir, result.DownloadPath, result.DownloadSize = s.workDir, s.path, s.size
	if s.extracts {
		result.ExtractDir = s.payload
	}
	if err != nil || req.Until == Downloaded {
		return result, err
	}

	found, err := s.binaries(asset)
	if err != nil {
		return result, err
	}
	var placements []placement
	if req.Upgrade != nil {
		placements, err = mapRecorded(*req.Upgrade, req.Release, asset, s, found)
	} else {
		placements, err = p.chooseNew(req, asset, s, found)
	}
	if err != nil {
		return result, err
	}

	installer := p.Installer
	if req.Upgrade != nil {
		installer = install.ForInstalled(installer)
	}
	for _, pl := range placements {
		p.report(Step{Kind: StepInstalling, Binary: pl.binary})
		if err := installer.Install(pl.source, pl.binary.InstallPath); err != nil {
			return result, fmt.Errorf("installing %s: %w", pl.binary.Name, err)
		}
		result.Binaries = append(result.Binaries, pl.binary)
	}

	if err := p.record(req, pattern, asset, &result); err != nil {
		return result, err
	}
	if !p.KeepDownloads {
		result.DownloadRemoved = removeWorkDir(s.workDir)
		if result.DownloadRemoved {
			p.report(Step{Kind: StepRemoved, Path: s.workDir})
		}
	}
	return result, nil
}

// report tells Progress about step, if anyone is listening.
func (p Pipeline) report(step Step) {
	if p.Progress != nil {
		p.Progress(step)
	}
}

// now reads the clock, defaulting to the system clock.
func (p Pipeline) now() time.Time {
	if p.Now == nil {
		return time.Now()
	}
	return p.Now()
}

// assetPattern returns the Asset pattern of req: the glob the user gave, or
// else that of the Package. A Package recorded before Asset
// patterns derives its own from the Asset and tag History recorded. Without
// either there is none.
func (req Request) assetPattern() platform.AssetPattern {
	pkg := req.Package
	switch {
	case req.AssetPattern != "":
		return platform.AssetPattern{Glob: req.AssetPattern, Given: true}
	case pkg == nil:
		return platform.AssetPattern{}
	case pkg.AssetPattern.Glob != "":
		return pkg.AssetPattern
	case pkg.Asset.Name != "":
		return platform.AssetPattern{Glob: platform.DeriveAssetPattern(pkg.Asset.Name, pkg.Tag)}
	default:
		return platform.AssetPattern{}
	}
}

// chosen is the Asset chooseAsset chose, and how.
type chosen struct {
	asset  github.Asset
	choice AssetChoice
	// pattern is the glob of the Asset pattern that chose the Asset, when
	// choice is PatternMatch.
	pattern string
	// rosetta reports that the Asset is built for amd64, the last resort of a
	// Mac with Apple silicon, which runs it under Rosetta 2. An Asset that a
	// given Asset pattern names is the user's choice, not a last resort,
	// whatever it is built for.
	rosetta bool
}

// chooseAsset chooses the Asset to download from req.Release by the platform
// and pattern, the Asset pattern of req, asking the Chooser when several
// match equally well.
func (p Pipeline) chooseAsset(req Request, pattern platform.AssetPattern) (chosen, error) {
	prefs := platform.Prefs{
		OS:              req.OS,
		Arch:            req.Arch,
		Libc:            p.Libc,
		Rosetta:         p.Rosetta,
		Formats:         p.Formats,
		ExcludePatterns: p.ExcludePatterns,
		Pattern:         pattern,
	}
	choice := platform.ChooseAsset(req.Release.Assets, req.Release.TagName, prefs)
	c := chosen{rosetta: choice.Rosetta}
	switch candidates := choice.Candidates; {
	case choice.Best != nil && choice.ByPattern:
		c.asset, c.choice, c.pattern = *choice.Best, PatternMatch, pattern.Glob
		return c, nil
	case choice.Best != nil && len(candidates) == 1:
		c.asset, c.choice = *choice.Best, OnlyMatch
		return c, nil
	case choice.Best != nil:
		c.asset, c.choice = *choice.Best, Preferred
		return c, nil
	case len(candidates) == 0:
		return chosen{}, noMatchingAsset(req, pattern, prefs)
	}
	i, err := p.Chooser.Asset(history.PackageLabel(req.Host, req.Owner, req.Repo), choice.Candidates)
	if err != nil {
		return chosen{}, fmt.Errorf("choosing asset: %w", err)
	}
	if i < 0 || i >= len(choice.Candidates) {
		return chosen{}, fmt.Errorf("choosing asset: choice %d out of range", i)
	}
	c.asset, c.choice = choice.Candidates[i], Prompted
	return c, nil
}

// noMatchingAsset returns the error for a Release with no Asset to choose
// for req: none that the given Asset pattern matches, or none for the
// platform prefs name.
func noMatchingAsset(req Request, pattern platform.AssetPattern, prefs platform.Prefs) error {
	names := make([]string, len(req.Release.Assets))
	for i, a := range req.Release.Assets {
		names[i] = a.Name
	}
	available := strings.Join(names, ", ")
	if pattern.Given {
		return fmt.Errorf("%w for --asset %q in release %s; available: %s", ErrNoMatchingAsset, pattern.Glob, req.Release.TagName, available)
	}
	return fmt.Errorf("%w for %s in release %s; available: %s", ErrNoMatchingAsset, prefs.Platform(), req.Release.TagName, available)
}

// record records the Install in History, with pattern, the Asset pattern of
// req, when it is a given one, or else the one derived from asset. A failure
// leaves the work directory in place, since the installed Binaries are not
// tracked.
func (p Pipeline) record(req Request, pattern platform.AssetPattern, asset github.Asset, result *Result) error {
	if !pattern.Given {
		pattern = platform.AssetPattern{Glob: platform.DeriveAssetPattern(asset.Name, req.Release.TagName)}
	}
	in := history.Install{
		Host:         req.Host,
		Owner:        req.Owner,
		Repo:         req.Repo,
		Tag:          req.Release.TagName,
		Asset:        history.AssetInfo{Name: asset.Name, URL: asset.DownloadURL, Digest: asset.Digest},
		AssetPattern: pattern,
		Binaries:     result.Binaries,
		OS:           req.OS,
		Arch:         req.Arch,
	}
	recorded, err := p.History.RecordInstall(in)
	if err != nil {
		return fmt.Errorf("recording the install: %w", err)
	}
	result.Recorded = recorded
	return nil
}
