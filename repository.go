package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Docker CE packages are not shipped in the base Debian archive. Limit trust
// in the vendor's public key to this one source, without apt-key.
const vendor = "https://download.docker.com/linux/debian"

// Docker Release (CE deb), fingerprint 9DC858229FC7DD38854AE2D88D81803C0EBFCD88.
// Review key rotations before changing the digest of the complete armored file.
const vendorKeySHA256 = "1500c1f56fa9e26b9b8f42452a553675796ade0807cdce11975eb98170b3a570"
const aptDir = "/etc/apt/sources.list.d"
const source = aptDir + "/rootless-switcher-docker.sources"

func dockerSource(release, key, arch string) (string, error) {
	codename, distro := "", ""
	for _, line := range strings.Split(release, "\n") {
		k, v, _ := strings.Cut(line, "=")
		if k == "VERSION_CODENAME" {
			codename = strings.Trim(v, "\"")
		}
		if k == "ID" {
			distro = strings.Trim(v, "\"")
		}
	}
	if distro != "debian" || !regexp.MustCompile("^[a-z]+$").MatchString(codename) || (arch != "amd64" && arch != "arm64") {
		return "", invalid
	}
	key = strings.TrimSpace(strings.ReplaceAll(key, "\r\n", "\n"))
	if !strings.HasPrefix(key, "-----BEGIN PGP PUBLIC KEY BLOCK-----\n") || !strings.HasSuffix(key, "-----END PGP PUBLIC KEY BLOCK-----") {
		return "", invalid
	}
	key = strings.ReplaceAll(key, "\n\n", "\n.\n")
	return fmt.Sprintf("Types: deb\nURIs: %s\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By:\n %s\n", vendor, codename, arch, strings.ReplaceAll(key, "\n", "\n ")), nil
}

func ensureDockerSource(o options) error {
	if data, e := system("/usr/bin/apt-cache", "show", "--no-all-versions", "docker-ce-rootless-extras").Output(); e == nil && strings.HasPrefix(string(data), "Package: docker-ce-rootless-extras\n") {
		return nil
	}
	msg := "Docker CE packages unavailable. Add the official Docker repository and its signing key?"
	if !o.repo && (o.quiet || !confirm(msg+" "+vendor)) {
		return errors.New("Configure the Docker APT source or pass --docker-repo")
	}
	if e := secureDir(aptDir, false); e != nil {
		return e
	}
	release, e := os.ReadFile("/etc/os-release")
	if e != nil {
		return e
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Get(vendor + "/gpg")
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", vendor, res.Status)
	}
	key, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil {
		return e
	}
	if fmt.Sprintf("%x", sha256.Sum256(key)) != vendorKeySHA256 {
		return errors.New("Docker signing key differs from the reviewed key. Check for key rotation before adding the Docker repository")
	}
	data, e := dockerSource(string(release), string(key), runtime.GOARCH)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(aptDir, ".rs-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.WriteString(data); e == nil {
		e = f.Chmod(0644)
	}
	ec := f.Close()
	if e != nil {
		return e
	}
	if ec != nil {
		return ec
	}
	if e = os.Link(f.Name(), source); e != nil {
		return e
	}
	fmt.Println("Added Docker source", source)
	return visible(system("/usr/bin/apt-get", "update"))
}
