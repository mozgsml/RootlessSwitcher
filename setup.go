package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const tool = "/usr/bin/dockerd-rootless-setuptool.sh"
const ctl = "/usr/bin/systemctl"

func existsFile(path string) bool {
	st, e := os.Stat(path)
	return e == nil && st.Mode().IsRegular() && st.Mode()&0111 != 0
}

func missing() []string {
	var packages []string
	for _, req := range []struct {
		pkg   string
		paths []string
	}{
		{"docker-ce-cli", []string{cli}}, {"docker-ce", []string{"/usr/bin/dockerd"}},
		{"docker-ce-rootless-extras", []string{tool, "/usr/bin/rootlesskit", "/usr/bin/dockerd-rootless.sh"}},
		{"uidmap", []string{"/usr/bin/newuidmap", "/usr/bin/newgidmap"}},
		{"slirp4netns", []string{"/usr/bin/slirp4netns"}}, {"iptables", []string{"/usr/sbin/iptables"}},
	} {
		for _, path := range req.paths {
			if !existsFile(path) {
				packages = append(packages, req.pkg)
				break
			}
		}
	}
	if _, e := os.Stat("/usr/lib/systemd/user/dbus.socket"); e != nil {
		packages = append(packages, "dbus-user-session")
	}
	if system(cli, "compose", "version").Run() != nil {
		packages = append(packages, "docker-compose-plugin")
	}
	return packages
}

func deps(o options) error {
	pkgs := missing()
	if len(pkgs) == 0 {
		return nil
	}
	fmt.Fprintln(os.Stderr, "Missing dependencies. APT may start system Docker:", strings.Join(pkgs, " "))
	if !o.install && (o.quiet || !confirm("Install packages?")) {
		return errors.New("Install dependencies or pass --install-deps")
	}
	if e := visible(system("/usr/bin/apt-get", "update")); e != nil {
		return e
	}
	if slices.Contains(pkgs, "docker-ce") || slices.Contains(pkgs, "docker-ce-rootless-extras") || slices.Contains(pkgs, "docker-ce-cli") || slices.Contains(pkgs, "docker-compose-plugin") {
		if e := ensureDockerSource(o); e != nil {
			return e
		}
	}
	cmd := append([]string{"install", "--no-remove", "-y"}, pkgs...)
	if e := visible(system("/usr/bin/apt-get", cmd...)); e != nil {
		return fmt.Errorf("%w. Check Docker APT source: https://docs.docker.com/engine/install/debian/", e)
	}
	if left := missing(); len(left) > 0 {
		return fmt.Errorf("Missing: %v", left)
	}
	return nil
}

func active() bool {
	if _, e := os.Stat("/run/docker.sock"); e == nil {
		return true
	}
	return system(ctl, "is-active", "--quiet", "docker.service", "docker.socket").Run() == nil
}

func manageSystem(quiet bool) error {
	if !active() && system(ctl, "is-enabled", "--quiet", "docker.service", "docker.socket").Run() != nil {
		return nil
	}
	fmt.Fprintln(os.Stderr, "System Docker runs as root. Socket access can give full control over the server. We recommend disabling it. Running containers may stop. You can disable it manually later.")
	if quiet || !confirm("Disable system Docker now?") {
		fmt.Fprintln(os.Stderr, "System Docker unchanged")
		return nil
	}
	if e := visible(system(ctl, "disable", "--now", "docker.service", "docker.socket")); e != nil {
		return e
	}
	if system(ctl, "is-active", "--quiet", "docker.service", "docker.socket").Run() == nil || system(ctl, "is-enabled", "--quiet", "docker.service", "docker.socket").Run() == nil {
		return errors.New("Failed to disable Docker")
	}
	return nil
}

func setup(o options, base string) error {
	if o.base != "" {
		base = o.base
	} else if !o.quiet {
		answer, e := ask(fmt.Sprintf("Base directory for new projects [%s]", base))
		if e != nil {
			return e
		}
		if answer != "" {
			base = answer
		}
	}
	if !validPath(base) {
		return invalid
	}
	if e := secureDir(base, true); e != nil {
		return e
	}
	if e := secureDir(filepath.Dir(link), true); e != nil {
		return e
	}
	st, e := os.Lstat(binary)
	if e != nil {
		return e
	}
	if owner(st) != 0 || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
		return denied
	}
	dest, e := os.Readlink(link)
	install := os.IsNotExist(e)
	if !install && (e != nil || dest != binary) {
		return fmt.Errorf("Path already occupied: %s", link)
	}
	fmt.Println("Project base", base)
	if _, e := os.Stat(base); os.IsNotExist(e) {
		fmt.Println("Create directory", base)
	}
	fmt.Println(link, "->", binary)
	if pkgs := missing(); len(pkgs) > 0 {
		fmt.Println("Required packages", strings.Join(pkgs, " "))
	}
	if active() {
		fmt.Println("System Docker is active. Disabling requires separate confirmation.")
	}
	if !o.quiet && !confirm("Apply settings?") {
		return errors.New("Cancelled")
	}
	if e = deps(o); e != nil {
		return e
	}
	if e = manageSystem(o.quiet); e != nil {
		return e
	}
	if e = saveBase(base); e != nil {
		return e
	}
	if install {
		if e = os.MkdirAll(filepath.Dir(link), 0755); e != nil {
			return e
		}
		if e = os.Symlink(binary, link); e != nil {
			return e
		}
	}
	actual, e := exec.LookPath("docker")
	if e != nil || actual != link {
		return fmt.Errorf("Check PATH, expected: %s", link)
	}
	fmt.Println("Ready. Create a project:", "docker rootless create <name>")
	return nil
}
