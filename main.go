package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

const (
	cli      = "/usr/bin/docker"
	binary   = "/usr/bin/rootless-switcher"
	link     = "/usr/local/bin/docker"
	safePath = "/usr/bin:/usr/sbin:/bin:/sbin"
)

var denied = errors.New("Access denied")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(a []string) error {
	if os.Geteuid() != os.Getuid() || os.Getegid() != os.Getgid() {
		return denied
	}
	if filepath.Base(os.Args[0]) != "docker" {
		if len(a) == 0 || a[0] == "--help" || a[0] == "-h" {
			a = []string{"rootless", "help"}
		}
		if a[0] == "setup" {
			return admin(a)
		}
	}
	if len(a) > 0 && a[0] == "rootless" {
		if len(a) > 1 && a[1] == "info" {
			return route(a[2:], true)
		}
		if len(a) == 1 || a[1] == "--help" || a[1] == "help" {
			fmt.Println("Show selected project: docker rootless info [compose -f FILE]")
			if os.Getuid() == 0 {
				fmt.Println("rootless-switcher setup [--home-base DIR] [--non-interactive] [--install-deps] [--docker-repo]\ndocker rootless list\ndocker rootless create [PROJECT] [--user LOGIN] [--home-base DIR | --home DIR]\ndocker rootless config get home-base\ndocker rootless config set home-base DIR")
			}
			return nil
		}
		return admin(a[1:])
	}
	return route(a, false)
}

func route(args []string, info bool) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	sel, err := parse(args, os.Getenv)
	if err != nil {
		return err
	}
	projects, err := discover(os.Getuid())
	if err != nil {
		return err
	}
	p, err := choose(projects, cwd, sel.paths)
	if errors.Is(err, outside) {
		fmt.Fprintln(os.Stderr, "Docker via RootlessSwitcher runs in Rootless mode only. Enter a project directory or specify a Compose file with -f.")
		if os.Getuid() == 0 {
			list(os.Stderr, projects)
			fmt.Fprintln(os.Stderr, "docker rootless list")
		}
	}
	if err != nil {
		return err
	}
	if err = sel.checkHost(p); err != nil {
		return err
	}
	root := os.Getuid() == 0
	if root {
		// Never retain an administrator's working directory outside the selected home.
		if !inside(p.home, cwd) {
			if err = sel.absolute(args, cwd); err != nil {
				return err
			}
			cwd = p.home
		}
		// Limit descriptors inherited from the administrator to stdin/out/err.
		entries, e := os.ReadDir("/proc/self/fd")
		if e != nil {
			return e
		}
		for _, entry := range entries {
			if fd, e := strconv.Atoi(entry.Name()); e == nil && fd > 2 {
				syscall.CloseOnExec(fd)
			}
		}
		if err = syscall.Setgroups([]int{p.gid}); err != nil {
			return err
		}
		if err = syscall.Setgid(p.gid); err != nil {
			return err
		}
		if err = syscall.Setuid(p.uid); err != nil {
			return err
		}
	}
	if os.Getuid() != p.uid || os.Geteuid() != p.uid {
		return denied
	}
	if err = os.Chdir(cwd); err != nil {
		return err
	}
	if !p.serviceInstalled() {
		return errors.New("Missing user docker.service")
	}
	if info {
		fmt.Printf("User: %s (%d)\nHome: %s\nSocket: %s\n", p.name, p.uid, p.home, p.socket())
		return nil
	}
	if err = p.checkSocket(); err != nil {
		return err
	}
	// no_new_privs is thread-local and must apply to the exec below. Do
	// not set it during setup, where newuidmap and newgidmap need setuid.
	runtime.LockOSThread()
	const prSetNoNewPrivs = 38
	if _, _, errno := syscall.Syscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); errno != 0 {
		return fmt.Errorf("cannot restrict exec privileges: %w", errno)
	}
	return syscall.Exec(cli, append([]string{"docker"}, args...), p.env(root, sel))
}
