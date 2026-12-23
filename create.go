package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
		return fmt.Errorf("%s: %s", tr("Home unavailable", "Каталог недоступен или занят"), home)
	}
	for _, db := range []string{"passwd", "group"} {
		err := system("/usr/bin/getent", db, name).Run()
		if status, ok := err.(*exec.ExitError); !ok || status.ExitCode() != 2 {
			return fmt.Errorf("%s: %s", tr("Name unavailable", "Имя недоступно или занято"), name)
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
		return fmt.Errorf("%s %s: %w", tr("Directory created, check useradd for", "Каталог создан, проверьте useradd для"), home, e)
	}
	fmt.Println(tr("Account created", "Учётная запись создана"), name, home)
	if e := provision(name, home); e != nil {
		return fmt.Errorf("%s %s: %w", tr("Incomplete setup. Check account and user service for", "Настройка не завершена. Проверьте учётную запись и службу пользователя"), name, e)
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
			return fmt.Errorf("%s: %s", tr("Missing subordinate ID range", "Нет диапазона идентификаторов"), f)
		}
	}
	check := p.cmd("/usr/bin/test", "!", "-w", "/run/docker.sock")
	check.Dir = "/"
	if check.Run() != nil {
		return fail("Unsafe access to system Docker socket", "Обнаружен доступ к системному сокету Docker")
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
	fmt.Println(tr("Starting Rootless Docker", "Запуск Rootless Docker"), name)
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
			fmt.Println(tr("Project ready", "Проект готов"), home)
			return nil
		}
		time.Sleep(time.Second)
	}
	return fail("Check systemctl --user status docker", "Проверьте systemctl --user status docker")
}
