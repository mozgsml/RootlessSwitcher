# Security review

## Scope

Internal engineering review of `0.1.0~dev6`, 2026-12-23. This review covers the wrapper and its installation path. It provides no independent certification. The test target was a disposable Debian 13 amd64 VM with systemd, Docker CE and two local Rootless Docker accounts.

## Trust boundaries

- Root controls the wrapper, its symlink, their parent directories, local account records and the configuration. Protect the server and the package distribution channel separately.
- A project owner controls project files, CLI plugins, credentials, the user service and the socket. Running a command as that owner can run project-controlled software. Review the project before supplying sensitive arguments, input or mounted files.
- RootlessSwitcher is a routing convenience. It cannot stop a shell user from running a different binary or contacting a reachable network service. Enforce filesystem permissions, group membership and network policy on the host. A separate daemon limits cross-project accidents but does not sandbox hostile tenants.
- A system Docker socket grants powerful access. See [Docker's warning about group membership](https://docs.docker.com/engine/install/linux-postinstall/). Do not grant project accounts access to it.

## Findings and changes

| Observation | Action in this build | Evidence |
|---|---|---|
| The original check of the system socket ran with only the primary group. It could miss access granted at login. | Provisioning checks login groups, rejects docker, sudo and root membership, and tests socket access with the full group list. | Unit checks for unsafe groups and malformed IDs. Both VM accounts lacked write access to the system socket. |
| The package source installer checked the format of a public key downloaded over HTTPS. | Pin the SHA-256 digest of the complete reviewed Docker key file, constrain its APT scope with Signed-By, and stop if it changes. | A fresh installation fetched Docker packages through the pinned source. |
| A later exec could gain privileges through a set-ID executable. | Set Linux [no_new_privs](https://man7.org/linux/man-pages/man2/pr_set_no_new_privs.2const.html) on the thread executing the Docker CLI. Provisioning helpers run separately. | The running CLI showed NoNewPrivs 1, effective capabilities 0, and the project's UID, GID and group. |
| Permissions could drift after registration. | Exclude shared homes and reject a world-writable socket. Check runtime directory ownership and privacy. | Unix socket tests cover symlinks, missing endpoints, wrong owners and unsafe permissions. |
| The initial Go 1.26.8 source scan reported 14 reachable standard library advisories. Reachability alone does not establish exploitability. | Select Go 1.26.12 and rebuild both architectures. | govulncheck v1.11.0 reported no known vulnerabilities in the updated source and both binaries. Database timestamp 2026-12-16 21:59 UTC. |

The Docker Release key fingerprint observed during setup was `9DC8 5822 9FC7 DD38 854A E2D8 8D81 803C 0EBF CD88`. The digest covers the exact armored file. If Docker rotates or reformats it, verify the new key through a trusted channel before changing the pin. The initial fingerprint came from the vendor's HTTPS endpoint. Existing administrator-managed APT sources keep their own trust policy.

## Checks performed

- Unit tests, Go race detector, go vet, source and binary vulnerability scans.
- Installation of the amd64 package, two project accounts, a custom home and login, Compose startup, cross-project selection conflicts, endpoint overrides, unauthorized commands, piped input and exit status.
- Verified that a synthetic administrator environment value and an extra open descriptor were absent after switching identities and executing Docker. Standard streams deliberately remain available.
- Checked the actual permissions of the system socket, wrapper, configuration and installation directory from both project accounts.

To repeat the local checks with a current [govulncheck](https://go.dev/doc/security/vuln/) installation:

```bash
make test
CGO_ENABLED=1 go test -race ./...
make deb ARCH=amd64
make deb ARCH=arm64
govulncheck ./...
govulncheck -mode=binary dist/rootless-switcher-amd64
govulncheck -mode=binary dist/rootless-switcher-arm64
```

Run the integration script only in a disposable VM, as described in the [README](README.md).

## Residual risk

The review did not independently verify every Docker plugin, external package, kernel, network policy or possible concurrent change to user-owned paths. Socket metadata checks cannot authenticate the service behind a socket controlled by the account owner. A project can change its own files after validation. Group checks at creation cannot prevent a later administrative change. Review group and filesystem permissions periodically. The arm64 artifacts were scanned but not executed. Recheck advisories and run tests on your deployment platform before production use.
