package platform

import "testing"

func TestMatchesGlob(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		asset   string
		pattern string
		want    bool
	}{
		{name: "glob", asset: "rg-14.1.1-x86_64-unknown-linux-musl.tar.gz", pattern: "*-musl.tar.gz", want: true},
		{name: "ignoring case", asset: "lazygit_0.44.1_Linux_x86_64.tar.gz", pattern: "LAZYGIT_*_linux_X86_64.TAR.GZ", want: true},
		{name: "a whole name only", asset: "tool-musl.tar.gz.sha256", pattern: "*-musl.tar.gz", want: false},
		{name: "malformed glob matches nothing", asset: "[", pattern: "[", want: false},
		{name: "escaped metacharacter matches only itself", asset: "toolx", pattern: "tool[*]", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := MatchesGlob(tt.asset, tt.pattern); got != tt.want {
				t.Errorf("MatchesGlob(%q, %q) = %v, want %v", tt.asset, tt.pattern, got, tt.want)
			}
		})
	}
}

func TestCheckGlob(t *testing.T) {
	t.Parallel()

	for _, glob := range []string{"*-musl.tar.gz", "tool_[0-9]*", "a]b"} {
		if err := CheckGlob(glob); err != nil {
			t.Errorf("CheckGlob(%q) = %v, want nil", glob, err)
		}
	}
	for _, glob := range []string{"[", "tool[0-9", "tool\\"} {
		if err := CheckGlob(glob); err == nil {
			t.Errorf("CheckGlob(%q) = nil, want it refused", glob)
		}
	}
}
