package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func blank(string) string { return "" }
func TestArguments(t *testing.T) {
	for _, tc := range []struct{ args, files, want string }{
		{"ps", "", ""}, {"run --user 0 alpine docker -H remote -f x", "", ""},
		{"build -f Dockerfile .", "x", ""}, {"compose up -d", "a:b", "a b"},
		{"-D compose --profile dev -fa --file=b --project-directory c up -d", "ignored", "a b c"},
		{"compose --env-file test -f a logs -f", "", "a"},
		{"compose -f - up", "ignored", ""},
		{"compose -f a exec app bash -c echo", "", "a"},
		{"compose run --rm app cmd -f x", "", ""},
		{"compose --project-directory=a config", "a/c", "a a/c"},
		{"compose rm -f", "", ""},
	} {
		s, e := parse(strings.Fields(tc.args), func(k string) string {
			if k == "COMPOSE_FILE" {
				return tc.files
			}
			return ""
		})
		if e != nil || strings.Join(s.paths, " ") != tc.want {
			t.Errorf("%s => %v %v", tc.args, s.paths, e)
		}
	}
	for _, args := range []string{"-H unix:///x ps", "-DHx ps", "--context=x ps", "-cprod ps", "--config /tmp ps", "compose -f", "compose --host=x ps"} {
		if _, e := parse(strings.Fields(args), blank); e == nil {
			t.Error(args)
		}
	}
}
func TestRouting(t *testing.T) {
	dir := t.TempDir()
	a := project{"a", dir + "/a", 101, 101}
	b := project{"other", dir + "/ab", 102, 102}
	ps := []project{a, b}
	for _, p := range ps {
		if e := os.MkdirAll(p.home+"/sub", 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p.home+"/f", nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Symlink(b.home+"/f", a.home+"/link"); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		cwd, files string
		uid        int
		err        error
	}{
		{a.home + "/sub", "", 101, nil}, {a.home, "link", 102, nil}, {a.home, "f link", 0, conflict},
		{dir, "ab/f", 102, nil}, {dir, "", 0, outside}, {b.home, "../a/f", 101, nil}, {a.home, dir, 0, outside},
	} {
		got, e := choose(ps, tc.cwd, strings.Fields(tc.files))
		if !errors.Is(e, tc.err) || got.uid != tc.uid {
			t.Error(tc, got, e)
		}
	}
	if _, e := choose(ps[:1], b.home, nil); !errors.Is(e, outside) {
		t.Fatal(e)
	}
	args := []string{"compose", "--file=ab/f", "up", "-d"}
	s, _ := parse(args, blank)
	if e := s.absolute(args, dir); e != nil || args[1] != "--file="+b.home+"/f" {
		t.Fatal(e, args)
	}
	s, _ = parse([]string{"compose", "ps"}, func(k string) string {
		if k == "COMPOSE_FILE" {
			return "a/f:a/f"
		}
		return ""
	})
	if e := s.absolute(nil, dir); e != nil || s.files != a.home+"/f:"+a.home+"/f" {
		t.Fatal(e, s)
	}
}
func TestEnvironment(t *testing.T) {
	p := project{"site1", "/srv/site1", 111, 222}
	t.Setenv("ROOT_SECRET", "never")
	t.Setenv("DOCKER_CONTEXT", "evil")
	t.Setenv("DOCKER_HOST", "unix:///var/run/docker.sock")
	if _, e := parse([]string{"ps"}, os.Getenv); e != redirect {
		t.Fatal(e)
	}
	t.Setenv("DOCKER_CONTEXT", "")
	s, e := parse([]string{"ps"}, os.Getenv)
	if e != nil || s.checkHost(p) != redirect {
		t.Fatal(s, e)
	}
	env := p.env(true, selection{})
	if strings.Contains(strings.Join(env, " "), "never") || !slices.Contains(env, "DOCKER_HOST=unix:///run/user/111/docker.sock") || !slices.Contains(env, "HOME=/srv/site1") {
		t.Fatal(env)
	}
}
func TestCreate(t *testing.T) {
	for _, tc := range []struct{ args, home, login string }{
		{"site", "/srv/site", "site"}, {"site --user ci --home-base=/opt", "/opt/site", "ci"}, {"--home /data/site", "/data/site", "site"},
		{"--home /data/site other", "", ""}, {"--home /data/site --home-base /x", "", ""}, {"site --user root:root", "", ""}, {"../a", "", ""}, {"site --home-base relative", "", ""}, {"site --user a --user b", "", ""},
	} {
		o, e := parseOptions("create", strings.Fields(tc.args))
		var h, u string
		if e == nil {
			h, u, e = o.target("/srv")
		}
		if h != tc.home || u != tc.login || (e != nil) != (tc.home == "") {
			t.Error(tc, h, u, e)
		}
	}
}
func TestLocale(t *testing.T) {
	for _, tc := range []struct {
		all, msg, lang string
		ru             bool
	}{
		{"", "ru_RU.UTF-8", "en", true}, {"C", "ru", "ru", false}, {"", "", "ru", true}, {"", "", "", false}, {"fr", "", "ru", false},
	} {
		m := map[string]string{"LC_ALL": tc.all, "LC_MESSAGES": tc.msg, "LANG": tc.lang}
		if locale(func(k string) string { return m[k] }) != tc.ru {
			t.Error(tc)
		}
	}
}
func TestSubIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ranges")
	if e := os.WriteFile(path, []byte("a:100000:65536\nb:1:100\nx:0:65536\n"), 0600); e != nil {
		t.Fatal(e)
	}
	m, e := ranges(path)
	if e != nil || !m["a"] || m["b"] || m["x"] {
		t.Fatal(m, e)
	}
}

func TestDockerSource(t *testing.T) {
	key := "-----BEGIN PGP PUBLIC KEY BLOCK-----\n\ncontent\n-----END PGP PUBLIC KEY BLOCK-----\n"
	src, e := dockerSource("ID=debian\nVERSION_CODENAME=trixie", key, "amd64")
	if e != nil || !strings.Contains(src, "Suites: trixie\n") || !strings.Contains(src, "\n .\n content\n") {
		t.Fatal(e, src)
	}
	for _, release := range []string{"ID=ubuntu\nVERSION_CODENAME=trixie", "VERSION_CODENAME=x y", "ID=debian"} {
		if _, e := dockerSource(release, key, "amd64"); e == nil {
			t.Error(release)
		}
	}
	if _, e := dockerSource("ID=debian\nVERSION_CODENAME=trixie", "wrong", "arm64"); e == nil {
		t.Error("expected key rejection")
	}
}
func TestSetupOptions(t *testing.T) {
	o, e := parseOptions("setup", []string{"--non-interactive", "--home-base", "/data", "--install-deps", "--docker-repo"})
	if e != nil || !o.repo || !o.install || !o.quiet || o.base != "/data" {
		t.Fatal(o, e)
	}
	for _, arg := range []string{"--home /srv/a", "--user ci", "--install-deps=false", "site1", "--home-base", "--unknown"} {
		if _, e := parseOptions("setup", strings.Fields(arg)); e == nil {
			t.Error(arg)
		}
	}
}
func TestRedirectAndCustomSeparator(t *testing.T) {
	s, e := parse([]string{"compose", "config"}, func(k string) string {
		return map[string]string{"COMPOSE_PATH_SEPARATOR": ";", "COMPOSE_FILE": "a;b", "DOCKER_HOST": "unix:///run/user/5/docker.sock"}[k]
	})
	if e != nil || !slices.Equal(s.paths, []string{"a", "b"}) || s.checkHost(project{uid: 5}) != nil || s.checkHost(project{uid: 6}) == nil {
		t.Fatal(s, e)
	}
}

func TestCanonicalComposePaths(t *testing.T) {
	dir := t.TempDir()
	if e := os.Mkdir(dir+"/sub", 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(dir+"/compose.yaml", nil, 0600); e != nil {
		t.Fatal(e)
	}
	args := []string{"compose", "-f../compose.yaml", "up", "-d"}
	s, e := parse(args, blank)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.absolute(args, dir+"/sub"); e != nil || args[1] != "-f"+dir+"/compose.yaml" || args[3] != "-d" {
		t.Fatal(e, args)
	}
}
