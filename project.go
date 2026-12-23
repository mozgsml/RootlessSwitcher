package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
)

type project struct {
	name, home string
	uid, gid   int
}

const marker = "trusted.rootless_switcher"

func (p project) tag() string     { return fmt.Sprintf("%d:%s:%s", p.uid, p.name, p.home) }
func (p project) runtime() string { return fmt.Sprintf("/run/user/%d", p.uid) }
func (p project) socket() string  { return p.runtime() + "/docker.sock" }
func (p project) credentials() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(p.uid), Gid: uint32(p.gid), Groups: []uint32{uint32(p.gid)}}}
}

func (p project) serviceInstalled() bool {
	path := p.home + "/.config/systemd/user/docker.service"
	if os.Getuid() == 0 {
		c := exec.Command("/usr/bin/test", "-f", path)
		c.Dir = "/"
		c.Env = []string{"PATH=" + safePath}
		c.SysProcAttr = p.credentials()
		return c.Run() == nil
	}
	st, e := os.Stat(path)
	return e == nil && st.Mode().IsRegular()
}

func owner(fi os.FileInfo) int { return int(fi.Sys().(*syscall.Stat_t).Uid) }
func (p project) checkSocket() error {
	return checkEndpoint(p.runtime(), p.uid)
}

func checkEndpoint(dir string, uid int) error {
	for _, path := range []string{dir, filepath.Join(dir, "docker.sock")} {
		st, e := os.Lstat(path)
		if e != nil {
			return fmt.Errorf("Rootless Docker unavailable: %w", e)
		}
		if owner(st) != uid || (path == dir && (!st.IsDir() || st.Mode().Perm()&0077 != 0)) ||
			(path != dir && (st.Mode()&os.ModeSocket == 0 || st.Mode().Perm()&0002 != 0)) {
			return fmt.Errorf("%w: %s", denied, path)
		}
	}
	return nil
}

func (p project) env(root bool, s selection) []string {
	var out []string
	if !root {
		for _, kv := range os.Environ() {
			k, _, _ := strings.Cut(kv, "=")
			switch k {
			case "HOME", "USER", "LOGNAME", "XDG_RUNTIME_DIR", "DOCKER_HOST", "DOCKER_CONTEXT", "DOCKER_TLS_VERIFY", "DOCKER_TLS", "DOCKER_CERT_PATH", "COMPOSE_FILE", "COMPOSE_PATH_SEPARATOR", "BUILDKIT_HOST", "BUILDX_BUILDER":
				continue
			}
			out = append(out, kv)
		}
	} else {
		out = []string{"PATH=" + safePath, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + p.runtime() + "/bus"}
		for _, k := range []string{"LANG", "LC_ALL", "LC_MESSAGES", "TERM", "COLORTERM"} {
			if v := os.Getenv(k); v != "" {
				out = append(out, k+"="+v)
			}
		}
	}
	if s.files != "" {
		out = append(out, "COMPOSE_FILE="+s.files, "COMPOSE_PATH_SEPARATOR="+s.sep)
	}
	return append(out, "HOME="+p.home, "USER="+p.name, "LOGNAME="+p.name, "XDG_RUNTIME_DIR="+p.runtime(), "DOCKER_HOST=unix://"+p.socket())
}

func accounts() ([]project, error) {
	data, e := os.ReadFile("/etc/passwd")
	if e != nil {
		return nil, e
	}
	var ps []project
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, ":")
		if len(f) != 7 {
			continue
		}
		u, e1 := strconv.Atoi(f[2])
		g, e2 := strconv.Atoi(f[3])
		if e1 != nil || e2 != nil || u <= 0 || g <= 0 || u >= 1<<32-1 || g >= 1<<32-1 || !filepath.IsAbs(f[5]) || f[5] == "/" {
			continue
		}
		ps = append(ps, project{f[0], filepath.Clean(f[5]), u, g})
	}
	return ps, nil
}

func ranges(path string) (map[string]bool, error) {
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return map[string]bool{}, nil
	}
	if e != nil {
		return nil, e
	}
	valid := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) != 3 {
			continue
		}
		start, _ := strconv.ParseUint(f[1], 10, 32)
		size, _ := strconv.ParseUint(f[2], 10, 32)
		if start > 0 && size >= 65536 && start+size <= 1<<32 {
			valid[f[0]] = true
		}
	}
	return valid, nil
}

func discover(uid int) ([]project, error) {
	all, e := accounts()
	if e != nil {
		return nil, e
	}
	us, e := ranges("/etc/subuid")
	if e != nil {
		return nil, e
	}
	gs, e := ranges("/etc/subgid")
	if e != nil {
		return nil, e
	}
	homes := map[string]int{}
	ids := map[int]int{}
	for _, p := range all {
		homes[p.home]++
		ids[p.uid]++
	}
	var ps []project
	for _, p := range all {
		if uid != 0 && p.uid != uid {
			continue
		}
		id := strconv.Itoa(p.uid)
		if !(us[p.name] || us[id]) || !(gs[p.name] || gs[id]) {
			continue
		}
		st, e := os.Lstat(p.home)
		if e != nil || !st.IsDir() || owner(st) != p.uid {
			continue
		}
		if uid == 0 {
			if !validPath(p.home) || secureDir(filepath.Dir(p.home), false) != nil {
				continue
			}
			buf := make([]byte, 8192)
			n, e := syscall.Getxattr(p.home, marker, buf)
			if e != nil || string(buf[:n]) != p.tag() {
				continue
			}
		}
		if homes[p.home] != 1 || ids[p.uid] != 1 {
			return nil, errors.New("Ambiguous home or UID")
		}
		if st.Mode().Perm()&0077 != 0 {
			// A broken project must not prevent use of unrelated accounts.
			continue
		}
		ps = append(ps, p)
	}
	return ps, nil
}

func inside(home, path string) bool { return path == home || strings.HasPrefix(path, home+"/") }

var outside = errors.New("Project not found")
var conflict = errors.New("Conflicting projects, specify files of one project")

func choose(ps []project, cwd string, paths []string) (project, error) {
	var found project
	if len(paths) == 0 {
		paths = []string{cwd}
	}
	for _, v := range paths {
		path, e := filepath.EvalSymlinks(abs(cwd, v))
		if e != nil {
			return project{}, e
		}
		ok := false
		for _, p := range ps {
			if !inside(p.home, path) {
				continue
			}
			if found.uid != 0 && found != p {
				return project{}, conflict
			}
			found = p
			ok = true
		}
		if !ok {
			return project{}, outside
		}
	}
	return found, nil
}

func list(w io.Writer, ps []project) {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	n := 0
	for _, p := range ps {
		if !p.serviceInstalled() {
			continue
		}
		if n == 0 {
			fmt.Fprintln(t, "PROJECT\tUSER\tHOME")
		}
		fmt.Fprintf(t, "%s\t%s\t%s\n", filepath.Base(p.home), p.name, p.home)
		n++
	}
	if n == 0 {
		fmt.Fprintln(t, "No projects")
	}
	t.Flush()
}
