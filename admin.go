package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const configDir = "/etc/rootless-switcher"
const configPath = configDir + "/config.json"

type options struct {
	base, home, name, login string
	quiet, install, repo    bool
}

func parseOptions(cmd string, a []string) (options, error) {
	var o options
	seen := map[string]bool{}
	for i := 0; i < len(a); i++ {
		k, v, eq := strings.Cut(a[i], "=")
		if seen[k] {
			return o, invalid
		}
		seen[k] = true
		switch k {
		case "--home-base", "--home", "--user":
			if cmd != "create" && k != "--home-base" {
				return o, invalid
			}
			if !eq {
				i++
				if i >= len(a) {
					return o, invalid
				}
				v = a[i]
			}
			if v == "" {
				return o, invalid
			}
			switch k {
			case "--home-base":
				o.base = v
			case "--home":
				o.home = v
			case "--user":
				o.login = v
			}
		case "--non-interactive", "--install-deps", "--docker-repo":
			if eq {
				return o, invalid
			}
			if k == "--docker-repo" {
				o.repo = true
			} else if k == "--non-interactive" {
				o.quiet = true
			} else {
				o.install = true
			}
		default:
			if cmd != "create" || o.name != "" || strings.HasPrefix(k, "-") {
				return o, invalid
			}
			o.name = a[i]
		}
	}
	if o.base != "" && o.home != "" {
		return o, invalid
	}
	return o, nil
}
func validPath(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && path != "/" && !strings.ContainsAny(path, ":\n\r\t\x00")
}
func (o options) target(base string) (string, string, error) {
	if o.base != "" {
		base = o.base
	}
	if o.home != "" {
		if !validPath(o.home) {
			return "", "", invalid
		}
		if o.name == "" {
			o.name = filepath.Base(o.home)
		}
		if o.name != filepath.Base(o.home) {
			return "", "", invalid
		}
		base = filepath.Dir(o.home)
	}
	if o.login == "" {
		o.login = o.name
	}
	if !validPath(base) || !regexp.MustCompile("^[a-z_][a-z0-9_-]{0,31}$").MatchString(o.login) || !regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$").MatchString(o.name) {
		return "", "", invalid
	}
	return base + "/" + o.name, o.login, nil
}

// Refuse symlinks and writable ancestors before privileged filesystem operations.
func secureDir(path string, missing bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return invalid
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		st, e := os.Lstat(dir)
		if e == nil {
			if !st.IsDir() || owner(st) != 0 || st.Mode().Perm()&0022 != 0 {
				return fmt.Errorf("%w: %s", denied, dir)
			}
		} else if !missing || !os.IsNotExist(e) {
			return e
		}
		if dir == "/" {
			return nil
		}
	}
}
func config() (map[string]json.RawMessage, string, error) {
	m := map[string]json.RawMessage{}
	base := "/srv"
	if e := secureDir(configDir, true); e != nil {
		return nil, "", e
	}
	st, e := os.Lstat(configPath)
	if os.IsNotExist(e) {
		return m, base, nil
	}
	if e != nil {
		return nil, "", e
	}
	if !st.Mode().IsRegular() || owner(st) != 0 || st.Mode().Perm()&0022 != 0 {
		return nil, "", denied
	}
	b, e := os.ReadFile(configPath)
	if e != nil {
		return nil, "", e
	}
	if e = json.Unmarshal(b, &m); e != nil {
		return nil, "", e
	}
	if m == nil {
		return nil, "", invalid
	}
	if raw, ok := m["home_base"]; ok {
		base = ""
		if json.Unmarshal(raw, &base) != nil || !validPath(base) {
			return nil, "", fmt.Errorf("%w: %s", invalid, configPath)
		}
	}
	return m, base, nil
}
func saveBase(base string) error {
	if !validPath(base) {
		return invalid
	}
	if err := secureDir(base, true); err != nil {
		return err
	}
	m, old, e := config()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(base, 0755); e != nil {
		return e
	}
	if old == base && m["home_base"] != nil {
		return nil
	}
	if e = os.MkdirAll(configDir, 0755); e != nil {
		return e
	}
	m["home_base"], _ = json.Marshal(base)
	f, e := os.CreateTemp(configDir, ".new-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(m)
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), configPath)
}
func admin(a []string) error {
	if os.Getuid() != 0 {
		return denied
	}
	syscall.Umask(0022)
	switch a[0] {
	case "list":
		if len(a) != 1 {
			return invalid
		}
		ps, e := discover(0)
		if e != nil {
			return e
		}
		list(os.Stdout, ps)
		return nil
	case "config":
		if len(a) == 4 && a[1] == "set" && a[2] == "home-base" {
			return saveBase(a[3])
		}
		if len(a) == 3 && a[1] == "get" && a[2] == "home-base" {
			_, base, e := config()
			if e == nil {
				fmt.Println(base)
			}
			return e
		}
		return invalid
	case "create", "setup":
		o, e := parseOptions(a[0], a[1:])
		if e != nil {
			return e
		}
		_, base, e := config()
		if e != nil {
			return e
		}
		tty := exec.Command("/usr/bin/test", "-t", "0")
		tty.Stdin = os.Stdin
		o.quiet = o.quiet || tty.Run() != nil
		if a[0] == "setup" {
			return setup(o, base)
		}
		home, login, e := o.target(base)
		if e != nil {
			return e
		}
		return create(o, home, login)
	}
	return invalid
}

var reader = bufio.NewReader(os.Stdin)

func ask(msg string) (string, error) {
	fmt.Fprint(os.Stderr, msg+" ")
	line, e := reader.ReadString('\n')
	return strings.TrimSpace(line), e
}
func confirm(msg string) bool {
	a, e := ask(msg + " [y/N]")
	if e != nil {
		return false
	}
	switch strings.ToLower(a) {
	case "y", "yes", "д", "да":
		return true
	}
	return false
}
func system(path string, args ...string) *exec.Cmd {
	c := exec.Command(path, args...)
	c.Dir = "/"
	c.Env = []string{"PATH=" + safePath, "HOME=/root", "LANG=C.UTF-8", "DEBIAN_FRONTEND=noninteractive"}
	return c
}
func visible(c *exec.Cmd) error {
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	if e := c.Run(); e != nil {
		return fmt.Errorf("%s: %w", c.Path, e)
	}
	return nil
}
