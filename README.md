# RootlessSwitcher

Run ordinary Docker commands against the right project's Rootless Docker daemon on a shared Debian server. Each project has its own Linux account, home directory and daemon. RootlessSwitcher is a single Go executable. It runs on demand and needs no background service or project database.

**Development build.** Start on a disposable machine. See the [specification](SPEC.md) and [security review](SECURITY.md) for the scope of the checks and remaining risks.

## Why use it?

Suppose you manage two sites from the same administrator SSH session. Switching accounts and exporting a socket path for each deployment is easy to forget. A command meant for one site can then act on the other site's containers.

With RootlessSwitcher, the working directory selects the project:

```bash
cd /srv/site1 && docker ps
cd /srv/site2 && docker ps
```

The first command lists containers for `site1`. The second lists those for `site2`. When invoked by root, the wrapper changes to the project owner's identity before executing Docker. A regular user can only use their own daemon. Successful routing adds nothing to Docker's output, including in CI pipelines.

## Install on Debian with systemd

Build a local package as described below, or download one from [GitHub Releases](https://github.com/mozgsml/RootlessSwitcher/releases) when available. Run these commands as root, using the actual filename for your architecture:

```bash
apt install ./rootless-switcher_0.1.0~dev6_amd64.deb
rootless-switcher setup
```

Press Enter to use `/srv` for new projects. To set a different default immediately, run `rootless-switcher setup --home-base /data/projects`. Settings live in `/etc/rootless-switcher/config.json`.

The wizard asks before installing missing packages. If APT cannot locate Docker CE, the wizard separately offers to add [Docker's Debian repository](https://docs.docker.com/engine/install/debian/). The signing key is scoped to the source in `/etc/apt/sources.list.d/rootless-switcher-docker.sources`. Installation of Docker packages may start the system daemon.

**Stopping the system daemon can interrupt running containers.** The wizard asks separately before disabling the system service and socket. Leave them running while you migrate workloads. The wrapper does not migrate containers and never falls back to system Docker when a project daemon fails.

For unattended setup, `--non-interactive` disables prompts. Add `--install-deps` to allow package installation and `--docker-repo` to allow adding Docker's repository if needed. Unattended setup leaves running system services enabled.

Open a fresh shell or run `hash -r` in Bash. Check that `command -v docker` prints `/usr/local/bin/docker`. The original CLI remains at `/usr/bin/docker` and bypasses the wrapper.

## Create a project

As root, with the default base directory:

```bash
docker rootless create site1
docker rootless list
cd /srv/site1 && docker ps
```

This creates the local account `site1` and home `/srv/site1`, provisions Rootless Docker and enables startup without an interactive login. Existing accounts and directories are never adopted. Only root can list projects.

| Task | Command |
|---|---|
| Inspect the selected owner, directory and socket | `docker rootless info` |
| Preview selection for a Compose file | `docker rootless info compose -f /srv/site1/compose.yaml` |
| Check the default base | `docker rootless config get home-base` |
| Set the base for future projects | `docker rootless config set home-base /data/projects` |
| Create one project under a different base | `docker rootless create site2 --home-base /mnt/apps` |
| Set the full path and a different login | `docker rootless create --home /opt/services/api --user ci-api` |

Choose either `--home-base` or `--home` when creating a project. Neither option changes the saved default. Changing the default leaves existing projects in place.

## Compose, SSH and CI

Put the application and its `compose.yaml` in `/srv/site1`. Make sure the project owner can read them.

```bash
cd /srv/site1 && docker compose up -d
docker compose -f /srv/site1/compose.yaml ps
```

Explicit Compose paths take precedence over the current directory. The second command works from outside the project. Files belonging to different projects in the same command cause an error.

Configure SSH public key access for the project account separately. Replace `server` with your hostname:

```bash
ssh site1@server 'cd /srv/site1 && docker compose -f compose.yaml up -d'
ssh site1@server 'docker compose -f /srv/site1/compose.yaml ps'
```

To bind-mount an application socket, specify its path on the server. Check access for both the project account and the mapped container user. Mount paths do not select a project.

## Security

[Rootless Docker](https://docs.docker.com/engine/security/rootless/) runs the daemon and containers without host root privileges. Anyone controlling a project daemon can still run containers and mount files accessible to that account.

- Use separate SSH keys for each project in CI. Keep administrator credentials out of build jobs.
- Keep project homes at `0700`. Restrict shared directories and sockets outside the home separately. Only root should be able to replace the wrapper, symlink or configuration.
- Mount only the application socket the container needs. Do not mount the system Docker socket into project containers. A Docker socket grants control of the corresponding daemon.
- Keep project users out of the system [docker group](https://docs.docker.com/engine/install/linux-postinstall/). Membership grants root-level privileges. Disable the system daemon and socket after migrating workloads.

Linux permissions enforce access control. A user can invoke the original CLI directly. SSH sessions are ordinary shell sessions without chroot, and world-readable host files remain visible. Set network policies separately.

## Troubleshooting

| Symptom | Action |
|---|---|
| Rootless-only warning | Enter the project directory or specify a Compose file with `-f`. Root also sees a project list. |
| Access denied or missing project | Check the login, home ownership and permissions, local account, subordinate IDs and extended attributes. |
| Daemon unavailable | Log in as the project owner and run `systemctl --user status docker`. |
| CI uses a different Docker | Check `command -v docker` and `PATH` in the same SSH session. |
| Endpoint conflict | Remove custom endpoint flags and check `DOCKER_CONTEXT` and `DOCKER_HOST`. |

## Limitations

- Projects use local accounts from `/etc/passwd`. The filesystem must support `trusted.*` extended attributes. Preserve `trusted.rootless_switcher` in backups. Moving a home by hand invalidates its binding.
- The base and its ancestors must belong to root and disallow group and other writes. If setup fails after `useradd`, inspect the partial account and user service. The wrapper keeps existing data.
- Global `-H`, `--context` and `--config` overrides are blocked. The wrapper strips administrator environment variables except for a small allowlist. Supply application settings through project files. When root selects a project from another directory, Compose paths are resolved before switching to the owner's home.
- Use local Compose files, `--project-directory` or the exported `COMPOSE_FILE` variable. The wrapper does not parse `.env` for project selection. For stdin via `-f -`, run from the project directory.
- Wrapper messages are in English. Docker, Compose and external system utilities retain their own output.

## Upgrade and remove

Install the newer local package with `apt install ./<package-file>.deb`, substituting the filename. Setup does not need to run again.

Before removing the package, inspect `readlink /usr/local/bin/docker`. Remove that symlink only if it points to `/usr/bin/rootless-switcher`. Then run `apt remove rootless-switcher`. Check which Docker your CI jobs now invoke. Accounts, project data, user services and configured Docker package sources remain in place.

## Build and test

Use Linux, Go 1.26.12 or a newer patched toolchain, Make and dpkg-deb.

```bash
make test
make deb
make deb ARCH=arm64
```

Find the packages and standalone binaries in `dist/`. On a **disposable Debian VM only**, run `bash tests/debian-smoke.sh --disposable-vm` as root after setup. It creates two accounts, provisions their daemons and pulls BusyBox. Discard the VM after testing.

Development testing on Debian 13 amd64 with real Rootless Docker covered account creation, directory and Compose selection, SSH deployments, image builds, piped input, interactive terminals, stopped daemons and Unix socket access from containers. The arm64 package was cross-compiled. Runtime tests on arm64 are pending.
