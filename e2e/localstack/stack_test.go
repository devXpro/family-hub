//go:build integration

package main

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// TestInstallArgs: Docker Desktop keeps the folders the user's (--no-chown, the arguments as before); a Linux Docker
// host gets install.sh's owners.
func TestInstallArgs(t *testing.T) {
	desktop := installArgs("/s/stack", "/src", true)
	want := []string{"--dir", "/s/stack", "--src", "/src", "--public-url", "https://hub.example.test:18443", "--proxy",
		"--port", "18480", "--no-up", "--no-chown", "--no-next"}
	if !slices.Equal(desktop, want) {
		t.Errorf("Docker Desktop: %q, want %q", desktop, want)
	}
	linux := installArgs("/s/stack", "/src", false)
	if slices.Contains(linux, "--no-chown") {
		t.Errorf("Linux: %q has --no-chown", linux)
	}
	if !slices.Equal(linux, slices.DeleteFunc(slices.Clone(want), func(a string) bool { return a == "--no-chown" })) {
		t.Errorf("Linux: %q", linux)
	}
}

func TestMissing(t *testing.T) {
	got := missing([]string{"fh-mod-a", "fh-mod-b", "fh-mod-c"}, []string{"fh-edge", "fh-deploy", "fh-mod-b"})
	if !slices.Equal(got, []string{"fh-mod-a", "fh-mod-c"}) {
		t.Errorf("missing: %q", got)
	}
	if got := missing(nil, []string{"fh-edge"}); got != nil {
		t.Errorf("nothing wanted: %q", got)
	}
}

// TestWriteFileMode: the mode is the one asked for whatever the umask (the CA bundle the hub reads is 0644 under the
// usual umask 077 of a shell made for secrets), and writeFile stays 0600.
func TestWriteFileMode(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir := t.TempDir()
	for _, c := range []struct {
		name  string
		write func(string) error
		mode  os.FileMode
	}{
		{"bundle.crt", func(p string) error { return writeFileMode(p, []byte("x"), 0o644) }, 0o644},
		{"secret.json", func(p string) error { return writeFile(p, []byte("x")) }, 0o600},
	} {
		p := filepath.Join(dir, "ca", c.name)
		if err := c.write(p); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != c.mode {
			t.Errorf("%s: mode %v, want %v", c.name, fi.Mode().Perm(), c.mode)
		}
		if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
			t.Errorf("%s: the temporary file is left: %v", c.name, err)
		}
	}
}
