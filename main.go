package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const (
	cli      = "/usr/bin/docker"
	binary   = "/usr/bin/rootless-switcher"
	link     = "/usr/local/bin/docker"
	safePath = "/usr/bin:/usr/sbin:/bin:/sbin"
)

var russian = locale(os.Getenv)

func locale(get func(string) string) bool {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := get(k); v != "" {
			if i := strings.IndexAny(v, "_.@-"); i >= 0 {
				v = v[:i]
			}
			return strings.EqualFold(v, "ru")
		}
	}
	return false
}
func tr(en, ru string) string {
	if russian {
		return ru
	}
	return en
}
func fail(en, ru string) error { return errors.New(tr(en, ru)) }

var denied = fail("Access denied", "Доступ запрещён")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(a []string) error {
	if os.Geteuid() != os.Getuid() {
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
			fmt.Println(tr("Show selected project", "Показать выбранный проект"), "— docker rootless info [compose -f FILE]")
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
		fmt.Fprintln(os.Stderr, tr("Docker via RootlessSwitcher runs in Rootless mode only. Enter a project directory or specify a Compose file with -f.", "Docker через RootlessSwitcher работает только в режиме Rootless. Перейдите в каталог проекта или укажите Compose-файл через -f."))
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
		return fail("Missing user docker.service", "Не настроена пользовательская служба docker.service")
	}
	if info {
		fmt.Printf("%s: %s (%d)\n%s: %s\n%s: %s\n", tr("User", "Пользователь"), p.name, p.uid, tr("Home", "Каталог"), p.home, tr("Socket", "Сокет"), p.socket())
		return nil
	}
	if err = p.checkSocket(); err != nil {
		return err
	}
	return syscall.Exec(cli, append([]string{"docker"}, args...), p.env(root, sel))
}
