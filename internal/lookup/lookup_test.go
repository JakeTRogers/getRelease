package lookup

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// writeFile puts an executable file at path.
func writeFile(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(path), 0o755); err != nil {
		t.Fatal(err)
	}
}

// symlink makes link lead to target.
func symlink(target, link string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}
	return os.Symlink(target, link)
}

// nothing is what Check finds when typing the name runs the Binary, or when it
// cannot tell.
func nothing(string) Findings { return Findings{} }

func TestCheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// missing leaves the Binary off disk.
		missing bool
		// lookPath is what looking up any name finds, in dir, which holds
		// the Binary at bin/bat and another file at usr/bin/bat.
		lookPath func(dir string) (string, error)
		want     func(dir string) Findings
	}{
		{
			name:     "another file comes first",
			lookPath: func(dir string) (string, error) { return filepath.Join(dir, "usr/bin/bat"), nil },
			want: func(dir string) Findings {
				return Findings{Shadowed: []Shadowed{{Name: "bat", InstallPath: filepath.Join(dir, "bin/bat"), By: filepath.Join(dir, "usr/bin/bat")}}}
			},
		},
		{
			name:     "the Binary itself",
			lookPath: func(dir string) (string, error) { return filepath.Join(dir, "bin/bat"), nil },
			want:     nothing,
		},
		{
			name: "a link to the Binary",
			lookPath: func(dir string) (string, error) {
				link := filepath.Join(dir, "links/bat")
				return link, symlink(filepath.Join(dir, "bin/bat"), link)
			},
			want: nothing,
		},
		{
			name: "the Binary in a directory that links to its own",
			lookPath: func(dir string) (string, error) {
				link := filepath.Join(dir, "linked-bin")
				return filepath.Join(link, "bat"), symlink(filepath.Join(dir, "bin"), link)
			},
			want: nothing,
		},
		{
			name:     "no file",
			lookPath: func(string) (string, error) { return "", &exec.Error{Name: "bat", Err: exec.ErrNotFound} },
			want:     func(dir string) Findings { return Findings{NotOnPath: []string{filepath.Join(dir, "bin/bat")}} },
		},
		{
			name: "a file relative to the current directory",
			lookPath: func(dir string) (string, error) {
				return filepath.Join(dir, "usr/bin/bat"), &exec.Error{Name: "bat", Err: exec.ErrDot}
			},
			want: nothing,
		},
		{
			name:     "a file that cannot be examined",
			lookPath: func(dir string) (string, error) { return filepath.Join(dir, "gone/bat"), nil },
			want:     nothing,
		},
		{
			name:     "another file, when the Binary cannot be examined",
			missing:  true,
			lookPath: func(dir string) (string, error) { return filepath.Join(dir, "usr/bin/bat"), nil },
			want:     nothing,
		},
		{
			name:     "no file, when the Binary cannot be examined",
			missing:  true,
			lookPath: func(string) (string, error) { return "", &exec.Error{Name: "bat", Err: exec.ErrNotFound} },
			want:     nothing,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			if !tt.missing {
				writeFile(t, filepath.Join(dir, "bin/bat"))
			}
			writeFile(t, filepath.Join(dir, "usr/bin/bat"))
			path := Path{GOOS: "linux", LookPath: func(string) (string, error) { return tt.lookPath(dir) }}

			if got, want := path.Check([]string{filepath.Join(dir, "bin/bat")}), tt.want(dir); !reflect.DeepEqual(got, want) {
				t.Errorf("Check() = %+v, want %+v", got, want)
			}
		})
	}
}

// TestCheckLooksUpTheNameTheUserTypes checks which name is looked up for a
// Binary, and that the same name is in what Check finds.
func TestCheckLooksUpTheNameTheUserTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		goos string
		file string
		want string
	}{
		{goos: "windows", file: "bat.exe", want: "bat"},
		{goos: "windows", file: "BAT.EXE", want: "BAT"},
		{goos: "windows", file: "bat-0.26", want: "bat-0.26"},
		{goos: "linux", file: "bat", want: "bat"},
		{goos: "linux", file: "bat.exe", want: "bat.exe"},
	}
	for _, tt := range tests {
		t.Run(tt.file+" on "+tt.goos, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			installPath, other := filepath.Join(dir, "bin", tt.file), filepath.Join(dir, "other", "bat.cmd")
			writeFile(t, installPath)
			writeFile(t, other)
			path := Path{GOOS: tt.goos, LookPath: func(file string) (string, error) {
				if file != tt.want {
					return "", &exec.Error{Name: file, Err: exec.ErrNotFound}
				}
				return other, nil
			}}

			want := Findings{Shadowed: []Shadowed{{Name: tt.want, InstallPath: installPath, By: other}}}
			if got := path.Check([]string{installPath}); !reflect.DeepEqual(got, want) {
				t.Errorf("Check() = %+v, want %+v", got, want)
			}
		})
	}
}

// TestSystemPath checks Check against the real lookup. It is the one test that
// sets PATH.
func TestSystemPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file needs no .exe here to be found")
	}
	dir := t.TempDir()
	bin, other := filepath.Join(dir, "bin"), filepath.Join(dir, "other")
	installPath := filepath.Join(bin, "bat")
	writeFile(t, installPath)
	writeFile(t, filepath.Join(other, "bat"))
	t.Chdir(dir)

	shadowed := Findings{Shadowed: []Shadowed{{Name: "bat", InstallPath: installPath, By: filepath.Join(other, "bat")}}}
	tests := []struct {
		name string
		path []string
		want Findings
	}{
		{name: "the Binary's directory first", path: []string{bin, other}},
		{name: "another directory first", path: []string{other, bin}, want: shadowed},
		{name: "only another directory", path: []string{other}, want: shadowed},
		{name: "neither directory", path: []string{filepath.Join(dir, "empty")}, want: Findings{NotOnPath: []string{installPath}}},
		{name: "a relative directory first", path: []string{"other", bin}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PATH", strings.Join(tt.path, string(filepath.ListSeparator)))

			if got := SystemPath().Check([]string{installPath}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Check() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
