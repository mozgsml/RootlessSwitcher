package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

type pathArg struct {
	index  int
	prefix string
}
type selection struct {
	paths, hosts []string
	refs         []pathArg
	files, sep   string
}

var redirect = fail("Explicit Docker endpoint or context conflicts with project", "Указанный демон или контекст Docker конфликтует с проектом")
var invalid = fail("Invalid arguments", "Неверные параметры")

func parse(a []string, get func(string) string) (selection, error) {
	s := selection{sep: get("COMPOSE_PATH_SEPARATOR")}
	if s.sep == "" {
		s.sep = ":"
	}
	if get("DOCKER_CONTEXT") != "" && get("DOCKER_CONTEXT") != "default" {
		return s, redirect
	}
	if host := get("DOCKER_HOST"); host != "" {
		s.hosts = append(s.hosts, host)
	}
	compose, sub, hasFile := false, "", false
	for i := 0; i < len(a); i++ {
		arg := a[i]
		key, value, inline := strings.Cut(arg, "=")
		if arg == "--" {
			if compose {
				break
			}
			return s, invalid
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if !compose {
				if arg != "compose" {
					return s, nil
				}
				compose = true
				continue
			}
			if sub != "" {
				break
			}
			sub = arg
			continue
		}
		if !compose && strings.HasPrefix(key, "-") && !strings.HasPrefix(key, "--") {
			short := strings.TrimLeft(key[1:], "D")
			if strings.HasPrefix(short, "H") || strings.HasPrefix(short, "c") {
				return s, redirect
			}
		}
		switch key {
		case "--host", "-H", "--context", "-c", "--config":
			if sub == "" {
				return s, redirect
			}
		}
		if !compose {
			switch key {
			case "--log-level", "-l", "--tlscacert", "--tlscert", "--tlskey":
				if !inline {
					i++
				}
			case "--debug", "-D", "--tls", "--tlsverify", "--help", "-h", "-v", "--version":
			default:
				if !strings.HasPrefix(key, "-l") {
					return s, fmt.Errorf("%w: %s", invalid, key)
				}
			}
			continue
		}
		// In these commands -f belongs to the subcommand.
		if (sub == "logs" || sub == "rm" || sub == "kill") && strings.HasPrefix(arg, "-f") {
			continue
		}
		prefix := ""
		if inline {
			prefix = key + "="
		}
		if strings.HasPrefix(arg, "-f") && len(arg) > 2 && !inline {
			key = "-f"
			value = arg[2:]
			inline = true
			prefix = "-f"
		}
		switch key {
		case "-f", "--file", "--project-directory", "--env-file", "-p", "--project-name", "--profile", "--parallel", "--progress", "--ansi":
			if !inline {
				i++
				if i >= len(a) {
					return s, invalid
				}
				value = a[i]
			}
			if value == "" {
				return s, invalid
			}
			if key == "-f" || key == "--file" {
				hasFile = true
			}
			if key == "-f" || key == "--file" || key == "--project-directory" || key == "--env-file" {
				if value != "-" {
					s.refs = append(s.refs, pathArg{i, prefix})
					if key != "--env-file" {
						s.paths = append(s.paths, value)
					}
				}
			}
		}
	}
	if compose && !hasFile {
		s.files = get("COMPOSE_FILE")
		if s.files != "" {
			for _, f := range strings.Split(s.files, s.sep) {
				if f == "" {
					return s, invalid
				}
				if f != "-" {
					s.paths = append(s.paths, f)
				}
			}
		}
	}
	return s, nil
}
func (s selection) checkHost(p project) error {
	for _, h := range s.hosts {
		if h != "unix://"+p.socket() {
			return redirect
		}
	}
	return nil
}
func abs(cwd, v string) string {
	if filepath.IsAbs(v) || v == "-" {
		return v
	}
	return cwd + "/" + v
}
func canonical(cwd, v string) (string, error) {
	if v == "-" {
		return v, nil
	}
	return filepath.EvalSymlinks(abs(cwd, v))
}
func (s *selection) absolute(a []string, cwd string) error {
	for _, r := range s.refs {
		path, e := canonical(cwd, strings.TrimPrefix(a[r.index], r.prefix))
		if e != nil {
			return e
		}
		a[r.index] = r.prefix + path
	}
	if s.files != "" {
		paths := strings.Split(s.files, s.sep)
		for i, v := range paths {
			path, e := canonical(cwd, v)
			if e != nil {
				return e
			}
			paths[i] = path
		}
		s.files = strings.Join(paths, s.sep)
	}
	return nil
}
