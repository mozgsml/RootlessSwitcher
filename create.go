package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (p project) cmd(path string, args ...string) *exec.Cmd {
	c := exec.Command(path, args...)
	c.Dir = p.home
	c.Env = p.env(true, selection{})
	c.SysProcAttr = p.credentials()
	return c
}

func probe(base string) error {
	d, e := os.MkdirTemp(base, ".rs-check-")
	if e != nil {
		return e
	}
	defer os.Remove(d)
	return syscall.Setxattr(d, marker, []byte("check"), 1)
}

func create(o options, home, name string) error {
	base := filepath.Dir(home)
	if e := secureDir(base, true); e != nil {
		return e
	}
	if _, e := os.Lstat(home); !os.IsNotExist(e) {
		return fmt.Errorf("Home unavailable: %s", home)
	}
	for _, db := range []string{"passwd", "group"} {
		err := system("/usr/bin/getent", db, name).Run()
		if status, ok := err.(*exec.ExitError); !ok || status.ExitCode() != 2 {
			return fmt.Errorf("Name unavailable: %s", name)
		}
	}
	if e := deps(o); e != nil {
		return e
	}
	if e := os.MkdirAll(base, 0755); e != nil {
		return e
	}
	if e := probe(base); e != nil {
		return fmt.Errorf("%s: %w", marker, e)
	}

	if e := os.Mkdir(home, 0700); e != nil {
		return e
	}
	if e := visible(system("/usr/sbin/useradd", "-U", "-M", "-d", home, "-s", "/bin/bash", name)); e != nil {
		return fmt.Errorf("Directory created, check useradd for %s: %w", home, e)
	}
	fmt.Println("Account created", name, home)
	if e := provision(name, home); e != nil {
		return fmt.Errorf("Incomplete setup. Check account and user service for %s: %w", name, e)
	}
	return nil
}

// A normal SSH login includes supplementary groups. Check that identity
// even if the system socket does not exist when the account is created.
func loginGroups(names, ids string) ([]uint32, error) {
	for _, name := range strings.Fields(names) {
		if name == "docker" || name == "root" || name == "sudo" {
			return nil, fmt.Errorf("unsafe project group: %s", name)
		}
	}
	var groups []uint32
	for _, id := range strings.Fields(ids) {
		gid, err := strconv.ParseUint(id, 10, 32)
		if err != nil || gid == 0 || gid == 1<<32-1 {
			return nil, denied
		}
		groups = append(groups, uint32(gid))
	}
	if len(groups) == 0 || len(groups) != len(strings.Fields(names)) {
		return nil, denied
	}
	return groups, nil
}

func (p project) checkLogin() error {
	names, err := system("/usr/bin/id", "-Gn", p.name).Output()
	if err != nil {
		return err
	}
	ids, err := system("/usr/bin/id", "-G", p.name).Output()
	if err != nil {
		return err
	}
	groups, err := loginGroups(string(names), string(ids))
	if err != nil {
		return err
	}
	check := p.cmd("/usr/bin/test", "!", "-w", "/run/docker.sock")
	check.Dir = "/"
	check.SysProcAttr.Credential.Groups = groups
	if check.Run() != nil {
		return errors.New("Cannot verify isolation from the system Docker socket")
	}
	return nil
}

func provision(name, home string) error {
	all, e := accounts()
	if e != nil {
		return e
	}
	var p project
	for _, a := range all {
		if a.name == name && a.home == home {
			p = a
		}
	}
	if p.uid == 0 {
		return denied
	}
	for _, f := range []string{"/etc/subuid", "/etc/subgid"} {
		valid, e := ranges(f)
		if e != nil {
			return e
		}
		if !valid[name] {
			return fmt.Errorf("Missing subordinate ID range: %s", f)
		}
	}
	if e = p.checkLogin(); e != nil {
		return e
	}
	if e = os.Chown(home, p.uid, p.gid); e != nil {
		return e
	}
	if e = syscall.Setxattr(home, marker, []byte(p.tag()), 1); e != nil {
		return e
	}
	if e = visible(system("/usr/bin/loginctl", "enable-linger", name)); e != nil {
		return e
	}
	if e = visible(system(ctl, "start", fmt.Sprintf("user@%d.service", p.uid))); e != nil {
		return e
	}
	fmt.Println("Starting Rootless Docker", name)
	args := []string{"install"}
	if active() {
		args = append(args, "--force")
	}
	if e = visible(p.cmd(tool, args...)); e != nil {
		return e
	}
	if e = visible(p.cmd(ctl, "--user", "enable", "--now", "docker.service")); e != nil {
		return e
	}
	for i := 0; i < 20; i++ {
		if p.checkSocket() == nil && p.cmd(cli, "info").Run() == nil {
			fmt.Println("Project ready", home)
			return nil
		}
		time.Sleep(time.Second)
	}
	return errors.New("Check systemctl --user status docker")
}
