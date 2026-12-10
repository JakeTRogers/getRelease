package history

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateID(t *testing.T) {
	t.Parallel()
	id := GenerateID()
	if len(id) != 8 {
		t.Fatalf("GenerateID length = %d; want 8", len(id))
	}
	if _, err := hex.DecodeString(id); err != nil {
		t.Fatalf("GenerateID not hex: %v", err)
	}
}

func TestStore_LoadNonExistent(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "history.json")
	s := NewStore(p)
	if err := s.Load(); err != nil {
		t.Fatalf("Load on non-existent file returned error: %v", err)
	}
	if got := s.Records(); len(got) != 0 {
		t.Fatalf("expected no records, got %d", len(got))
	}
}

func TestStore_SaveAndLoad(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "history.json")
	s := NewStore(p)

	rec := Record{
		Owner:    "alice",
		Repo:     "proj",
		Tag:      "v1",
		PinLevel: PinMinor,
		Asset:    AssetInfo{Name: "asset.tar.gz", URL: "https://example"},
		Binaries: []Binary{{Name: "prog", InstalledAs: "prog", InstallPath: ""}},
		OS:       "linux",
		Arch:     "amd64",
	}
	if err := s.Add(rec); err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	s2 := NewStore(p)
	if err := s2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	rs := s2.Records()
	if len(rs) != 1 {
		t.Fatalf("expected 1 record, got %d", len(rs))
	}
	if rs[0].Owner != rec.Owner || rs[0].Repo != rec.Repo || rs[0].Tag != rec.Tag {
		t.Fatalf("record mismatch: got %+v want %+v", rs[0], rec)
	}
	if rs[0].PinLevel != rec.PinLevel {
		t.Fatalf("PinLevel = %q, want %q", rs[0].PinLevel, rec.PinLevel)
	}
}

func TestStore_Add_Deduplication(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))

	r1 := Record{Owner: "o", Repo: "r", Tag: "v1", PinLevel: PinPatch, Binaries: []Binary{{Name: "b1"}}}
	if err := s.Add(r1); err != nil {
		t.Fatalf("Add r1: %v", err)
	}
	r2 := Record{Owner: "o", Repo: "r", Tag: "v2", PinLevel: PinMinor, Binaries: []Binary{{Name: "b2"}}}
	if err := s.Add(r2); err != nil {
		t.Fatalf("Add r2: %v", err)
	}
	rs := s.Records()
	if len(rs) != 1 {
		t.Fatalf("expected 1 record after dedupe, got %d", len(rs))
	}
	if rs[0].Tag != "v2" {
		t.Fatalf("expected tag updated to v2, got %s", rs[0].Tag)
	}
	if rs[0].PinLevel != PinMinor {
		t.Fatalf("expected PinLevel updated to %q, got %q", PinMinor, rs[0].PinLevel)
	}
}

func TestStore_Add_SameRepoOnDifferentHostsCoexist(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))

	if err := s.Add(Record{Owner: "acme", Repo: "tool", Tag: "v1", PinLevel: PinPatch, Binaries: []Binary{{Name: "tool", InstallPath: "/gh/tool"}}}); err != nil {
		t.Fatalf("Add github.com record: %v", err)
	}
	if err := s.Add(Record{Owner: "acme", Repo: "tool", Host: "acme.ghe.com", Tag: "v2", Binaries: []Binary{{Name: "tool", InstallPath: "/ghe/tool"}}}); err != nil {
		t.Fatalf("Add GHE record: %v", err)
	}

	rs := s.Records()
	if len(rs) != 2 {
		t.Fatalf("records = %d, want 2: %+v", len(rs), rs)
	}
	if rs[0].Host != "" || rs[0].Tag != "v1" || rs[0].PinLevel != PinPatch || rs[0].Binaries[0].InstallPath != "/gh/tool" {
		t.Fatalf("github.com record was changed: %+v", rs[0])
	}
	if rs[1].Host != "acme.ghe.com" || rs[1].Tag != "v2" || rs[1].Binaries[0].InstallPath != "/ghe/tool" {
		t.Fatalf("GHE record = %+v", rs[1])
	}
}

func TestStore_Add_UpdatesSameHostIgnoringCase(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		first, again string
	}{
		{"empty host and github.com are the same", "", "github.com"},
		{"host case is ignored", "Acme.GHE.com", "acme.ghe.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewStore(filepath.Join(t.TempDir(), "history.json"))
			if err := s.Add(Record{Owner: "acme", Repo: "tool", Host: tt.first, Tag: "v1"}); err != nil {
				t.Fatalf("Add first: %v", err)
			}
			if err := s.Add(Record{Owner: "Acme", Repo: "Tool", Host: tt.again, Tag: "v2"}); err != nil {
				t.Fatalf("Add again: %v", err)
			}
			rs := s.Records()
			if len(rs) != 1 || rs[0].Tag != "v2" {
				t.Fatalf("records = %+v, want one record at v2", rs)
			}
		})
	}
}

func TestStore_Add_ClearsPinLevel(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))

	if err := s.Add(Record{Owner: "o", Repo: "r", Tag: "v1.2.3", PinLevel: PinMajor}); err != nil {
		t.Fatalf("Add initial record: %v", err)
	}
	if err := s.Add(Record{Owner: "o", Repo: "r", Tag: "v1.2.4"}); err != nil {
		t.Fatalf("Add updated record: %v", err)
	}

	rs := s.Records()
	if len(rs) != 1 {
		t.Fatalf("expected 1 record after update, got %d", len(rs))
	}
	if rs[0].PinLevel != PinNone {
		t.Fatalf("expected PinLevel to be cleared, got %q", rs[0].PinLevel)
	}
}

func TestStore_Add_ReinstallReplacesOSAndArch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		firstOS, firstArch string
		againOS, againArch string
	}{
		{"arch changes", "linux", "amd64", "linux", "arm64"},
		{"os changes", "linux", "amd64", "darwin", "amd64"},
		{"os and arch change", "linux", "amd64", "darwin", "arm64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewStore(filepath.Join(t.TempDir(), "history.json"))
			if err := s.Add(Record{Owner: "acme", Repo: "tool", Tag: "v1", PinLevel: PinMinor, OS: tt.firstOS, Arch: tt.firstArch}); err != nil {
				t.Fatalf("Add first install: %v", err)
			}
			first := s.FindByRepo("", "acme", "tool")
			if first == nil {
				t.Fatal("FindByRepo after first install = nil")
			}

			if err := s.Add(Record{Owner: "acme", Repo: "tool", Tag: "v1", PinLevel: PinMinor, OS: tt.againOS, Arch: tt.againArch}); err != nil {
				t.Fatalf("Add reinstall: %v", err)
			}

			got := s.FindByRepo("", "acme", "tool")
			if got == nil {
				t.Fatal("FindByRepo after reinstall = nil")
			}
			if got.OS != tt.againOS || got.Arch != tt.againArch {
				t.Errorf("OS/Arch = %s/%s, want %s/%s", got.OS, got.Arch, tt.againOS, tt.againArch)
			}
			if got.ID != first.ID {
				t.Errorf("ID = %q, want original %q", got.ID, first.ID)
			}
			if !got.InstalledAt.Equal(first.InstalledAt) {
				t.Errorf("InstalledAt = %v, want original %v", got.InstalledAt, first.InstalledAt)
			}
			if got.PinLevel != PinMinor {
				t.Errorf("PinLevel = %q, want %q", got.PinLevel, PinMinor)
			}
		})
	}
}

func TestStore_LoadNormalizesInvalidPinLevel(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "history.json")
	data := `{"version":1,"records":[{"id":"rec1","owner":"ok","repo":"r","tag":"v1.0.0","pinLevel":"bogus","asset":{"name":"a","url":"u"},"binaries":[]}]}`
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}

	s := NewStore(p)
	if err := s.Load(); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	rs := s.Records()
	if len(rs) != 1 {
		t.Fatalf("expected 1 valid record loaded, got %d", len(rs))
	}
	if rs[0].PinLevel != PinNone {
		t.Fatalf("PinLevel = %q, want %q", rs[0].PinLevel, PinNone)
	}
}

func TestStore_AddRejectsInvalidPinLevel(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))

	err := s.Add(Record{Owner: "o", Repo: "r", PinLevel: PinLevel("invalid")})
	if err == nil {
		t.Fatal("Add returned nil error, want invalid pin level error")
	}
	if got := err.Error(); got != `invalid pin level "invalid"` {
		t.Fatalf("Add error = %q, want %q", got, `invalid pin level "invalid"`)
	}
	if len(s.Records()) != 0 {
		t.Fatalf("records = %d, want 0", len(s.Records()))
	}
}

func TestParsePinLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    PinLevel
		wantErr bool
	}{
		{
			name:  "patch",
			input: "patch",
			want:  PinPatch,
		},
		{
			name:  "minor uppercase",
			input: "MINOR",
			want:  PinMinor,
		},
		{
			name:  "major mixed case",
			input: "Major",
			want:  PinMajor,
		},
		{
			name:    "empty string",
			input:   "",
			wantErr: true,
		},
		{
			name:    "invalid value",
			input:   "latest",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParsePinLevel(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParsePinLevel(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if got != tt.want {
				t.Fatalf("ParsePinLevel(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestStore_Remove(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))
	r := Record{Owner: "x", Repo: "y"}
	if err := s.Add(r); err != nil {
		t.Fatalf("Add: %v", err)
	}
	rs := s.Records()
	if len(rs) != 1 {
		t.Fatalf("expected 1 record, got %d", len(rs))
	}
	id := rs[0].ID
	if ok := s.Remove(id); !ok {
		t.Fatalf("expected Remove to return true")
	}
	if len(s.Records()) != 0 {
		t.Fatalf("expected 0 records after remove")
	}
}

func TestStore_FindByBinary(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))
	if err := s.Add(Record{Owner: "a", Repo: "b", Binaries: []Binary{{Name: "bin1", InstalledAs: "bin1"}}}); err != nil {
		t.Fatalf("Add first record: %v", err)
	}
	if err := s.Add(Record{Owner: "c", Repo: "d", Binaries: []Binary{{Name: "other", InstalledAs: "other"}}}); err != nil {
		t.Fatalf("Add second record: %v", err)
	}

	found := s.FindByBinary("bin1")
	if len(found) != 1 {
		t.Fatalf("expected 1 result, got %d", len(found))
	}
	if found[0].Owner != "a" {
		t.Fatalf("unexpected owner: %s", found[0].Owner)
	}
}

func TestStore_FindByRepo(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))
	if err := s.Add(Record{Owner: "o1", Repo: "r1"}); err != nil {
		t.Fatalf("Add first repo record: %v", err)
	}
	if err := s.Add(Record{Owner: "o2", Repo: "r2"}); err != nil {
		t.Fatalf("Add second repo record: %v", err)
	}

	got := s.FindByRepo("", "o2", "r2")
	if got == nil {
		t.Fatalf("expected to find record for o2/r2")
	}
	if got.Owner != "o2" || got.Repo != "r2" {
		t.Fatalf("found unexpected record: %+v", got)
	}
}

func TestStore_FindByRepo_MatchesHost(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))
	for _, host := range []string{"", "acme.ghe.com"} {
		if err := s.Add(Record{Owner: "acme", Repo: "tool", Host: host, Tag: "host-" + host}); err != nil {
			t.Fatalf("Add %q: %v", host, err)
		}
	}

	tests := []struct {
		name    string
		host    string
		wantTag string
	}{
		{"empty host is github.com", "", "host-"},
		{"explicit github.com", "github.com", "host-"},
		{"ghe host", "acme.ghe.com", "host-acme.ghe.com"},
		{"ghe host ignores case", "ACME.ghe.com", "host-acme.ghe.com"},
		{"unknown host", "other.ghe.com", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := s.FindByRepo(tt.host, "acme", "tool")
			if tt.wantTag == "" {
				if got != nil {
					t.Fatalf("FindByRepo = %+v, want nil", got)
				}
				return
			}
			if got == nil || got.Tag != tt.wantTag {
				t.Fatalf("FindByRepo = %+v, want tag %q", got, tt.wantTag)
			}
		})
	}
}

func TestStore_FindAllByRepo(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))
	for _, r := range []Record{
		{Owner: "acme", Repo: "tool"},
		{Owner: "Acme", Repo: "Tool", Host: "acme.ghe.com"},
		{Owner: "acme", Repo: "other"},
	} {
		if err := s.Add(r); err != nil {
			t.Fatalf("Add %+v: %v", r, err)
		}
	}

	if got := s.FindAllByRepo("ACME", "tool"); len(got) != 2 {
		t.Fatalf("FindAllByRepo(acme/tool) = %+v, want both Hosts", got)
	}
	if got := s.FindAllByRepo("acme", "other"); len(got) != 1 {
		t.Fatalf("FindAllByRepo(acme/other) = %+v, want 1", got)
	}
	if got := s.FindAllByRepo("acme", "missing"); len(got) != 0 {
		t.Fatalf("FindAllByRepo(acme/missing) = %+v, want none", got)
	}
}

func TestStore_RepoMatchingIgnoresCase(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))
	if err := s.Add(Record{Owner: "JuneGunn", Repo: "FZF", Tag: "v1.0.0"}); err != nil {
		t.Fatalf("Add initial record: %v", err)
	}

	if got := s.FindByRepo("", "junegunn", "fzf"); got == nil {
		t.Fatal("FindByRepo(junegunn, fzf) = nil, want the JuneGunn/FZF record")
	}

	// Re-adding under GitHub's canonical spelling updates the record in
	// place instead of creating a duplicate.
	if err := s.Add(Record{Owner: "junegunn", Repo: "fzf", Tag: "v1.1.0"}); err != nil {
		t.Fatalf("Add canonical record: %v", err)
	}
	records := s.Records()
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1: %+v", len(records), records)
	}
	if records[0].Owner != "junegunn" || records[0].Repo != "fzf" || records[0].Tag != "v1.1.0" {
		t.Fatalf("record = %+v, want junegunn/fzf at v1.1.0", records[0])
	}
}

func TestStore_Prune(t *testing.T) {
	t.Parallel()
	s := NewStore(filepath.Join(t.TempDir(), "history.json"))

	// create a real file to represent an installed binary
	p := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := s.Add(Record{Owner: "keep", Repo: "r1", Binaries: []Binary{{InstallPath: p}}}); err != nil {
		t.Fatalf("Add keep record: %v", err)
	}
	if err := s.Add(Record{Owner: "rm", Repo: "r2", Binaries: []Binary{{InstallPath: "/non/existent/path"}}}); err != nil {
		t.Fatalf("Add remove record: %v", err)
	}

	removed, err := s.Prune()
	if err != nil {
		t.Fatalf("Prune error: %v", err)
	}
	if len(removed) != 1 {
		t.Fatalf("expected 1 removed record, got %d", len(removed))
	}
	if len(s.Records()) != 1 {
		t.Fatalf("expected 1 kept record, got %d", len(s.Records()))
	}
}

func TestStore_LoadInvalidVersion(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(p, []byte("{\"version\":99,\"records\":[]}"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewStore(p)
	if err := s.Load(); err == nil {
		t.Fatalf("expected Load to error on invalid version")
	}
}

func TestStore_LoadMalformedRecord(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "history.json")
	data := `{"version":1,"records":[{"owner":"ok","repo":"r","id":"1","tag":"v","asset":{"name":"a","url":"u"},"binaries":[]}, 123]}`
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewStore(p)
	if err := s.Load(); err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	rs := s.Records()
	if len(rs) != 1 {
		t.Fatalf("expected 1 valid record loaded, got %d", len(rs))
	}
	if rs[0].Owner != "ok" {
		t.Fatalf("unexpected owner: %s", rs[0].Owner)
	}
}

func TestStore_SetInstallPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		id       string
		oldPath  string
		wantOK   bool
		wantPath string
	}{
		{name: "matching binary", id: "a1", oldPath: "/old/tool", wantOK: true, wantPath: "/new/tool"},
		{name: "unknown record", id: "zz", oldPath: "/old/tool", wantOK: false, wantPath: "/old/tool"},
		{name: "unknown path", id: "a1", oldPath: "/elsewhere/tool", wantOK: false, wantPath: "/old/tool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := NewStore(filepath.Join(t.TempDir(), "history.json"))
			if err := s.Add(Record{ID: "a1", Owner: "alice", Repo: "proj", Binaries: []Binary{{Name: "tool", InstalledAs: "tool", InstallPath: "/old/tool"}}}); err != nil {
				t.Fatal(err)
			}
			before := s.Records()[0].UpdatedAt

			if got := s.SetInstallPath(tt.id, tt.oldPath, "/new/tool"); got != tt.wantOK {
				t.Fatalf("SetInstallPath = %v; want %v", got, tt.wantOK)
			}
			rec := s.Records()[0]
			if got := rec.Binaries[0].InstallPath; got != tt.wantPath {
				t.Fatalf("InstallPath = %q; want %q", got, tt.wantPath)
			}
			if !rec.UpdatedAt.Equal(before) {
				t.Fatalf("UpdatedAt changed from %v to %v", before, rec.UpdatedAt)
			}
		})
	}
}
