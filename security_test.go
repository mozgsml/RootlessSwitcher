package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoginGroups(t *testing.T) {
	for _, tc := range []struct{ names, ids string }{
		{"site docker", "101 102"}, {"root", "0"}, {"site sudo", "101 27"}, {"site", "0"}, {"site", "bad"}, {"", ""}, {"site", "101 102"},
	} {
		if _, err := loginGroups(tc.names, tc.ids); err == nil {
			t.Errorf("accepted %v", tc)
		}
	}
	g, err := loginGroups("site readers", "111 222")
	if err != nil || !slices.Equal(g, []uint32{111, 222}) {
		t.Fatal(g, err)
	}
}

func TestEndpoint(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	sock := filepath.Join(dir, "docker.sock")
	uid := os.Getuid()
	if checkEndpoint(dir, uid) == nil {
		t.Fatal("missing socket accepted")
	}
	if e := os.Symlink("/dev/null", sock); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(checkEndpoint(dir, uid), denied) {
		t.Fatal("symlink accepted")
	}
	if e := os.Remove(sock); e != nil {
		t.Fatal(e)
	}
	ln, e := net.Listen("unix", sock)
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	if e = os.Chmod(sock, 0660); e != nil {
		t.Fatal(e)
	}
	if e = checkEndpoint(dir, uid); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(checkEndpoint(dir, uid+1), denied) {
		t.Fatal("wrong owner accepted")
	}
	if e = os.Chmod(sock, 0666); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(checkEndpoint(dir, uid), denied) {
		t.Fatal("world writable socket accepted")
	}
	if e = os.Chmod(sock, 0660); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(dir, 0755); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(checkEndpoint(dir, uid), denied) {
		t.Fatal("shared runtime directory accepted")
	}
}

func TestUnprivilegedInterface(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("requires a normal user")
	}
	for _, cmd := range []string{"rootless list", "rootless config get home-base", "rootless create a", "rootless setup"} {
		if err := run(strings.Fields(cmd)); !errors.Is(err, denied) {
			t.Error(cmd, err)
		}
	}
}

func TestNoAdminSecrets(t *testing.T) {
	p := project{"site", "/srv/site", 101, 101}
	for _, key := range []string{"SSH_AUTH_SOCK", "DOCKER_CONFIG", "DOCKER_AUTH_CONFIG", "AWS_SECRET_ACCESS_KEY", "LD_PRELOAD", "BUILDKIT_HOST", "HTTP_PROXY", "PATH"} {
		t.Setenv(key, "sensitive-value")
	}
	if strings.Contains(strings.Join(p.env(true, selection{}), "\n"), "sensitive-value") {
		t.Fatal("inherited administrator environment")
	}
}
