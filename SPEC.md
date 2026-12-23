# RootlessSwitcher specification

## Purpose and platform

Build a transparent Go wrapper for the Docker CLI on Debian with systemd. Multiple projects share one server. Each project has a local Linux account, a home directory and a Rootless Docker daemon. An administrator must be able to work locally and over SSH without manually switching users or exporting a socket path.

Ship one executable without an additional daemon or project database. Install the wrapper at `/usr/local/bin/docker` through a symlink to `/usr/bin/rootless-switcher`. Keep the original CLI at `/usr/bin/docker`. Protect the executable, link, configuration and their parent directories against writes by ordinary users.

## Transparent execution

- Ordinary commands must work from a project directory without special flags or prior knowledge of the wrapper. Add no output after successful routing. Preserve the CLI arguments, working directory where accessible, standard streams, terminal behavior, signals and exit status, including pipelines and machine-readable output.
- Only root may assume a project's identity. Set supplementary groups, GID and UID before running Docker. Limit inherited environment variables and file descriptors. Never pass administrator secrets to the project. Non-root callers retain their UID and may use only their own project. Reject another owner's project even if the caller can read its Compose file.
- Select the socket at `/run/user/<uid>/docker.sock` automatically. Check its type, ownership and runtime directory permissions. Reject conflicting endpoints, global host/context overrides and unsafe runtime directories. Never retry against another daemon or fall back to system Docker.
- Keep wrapper administration under `docker rootless`. Ordinary Docker commands and plugins do not require a subcommand allowlist. Respect flag scope. For instance, `docker build -f Dockerfile .` must not select a project from the Dockerfile. The `--user` in `docker run` refers to a container user. Keep arguments to commands inside a container intact.
- Use `docker rootless info` to show the selected user, home and socket without requiring a running daemon. Accept a command for selection preview, for example `docker rootless info compose -f FILE`.

## Language

All project documentation, built-in help, prompts, tables, errors and diagnostics are in English regardless of the caller's locale. Preserve original Docker, Compose and external tool output. Keep paths, login names and machine-readable data unchanged.

## Distribution and updates

Distribute local DEB files through GitHub Releases after release approval. A dedicated APT repository for RootlessSwitcher is deferred until there is demand. A typical first installation as root on amd64 uses the following commands with the actual package filename:

```sh
apt install ./rootless-switcher_0.1.0~dev6_amd64.deb
rootless-switcher setup
```

The package supplies the executable. The administrator runs setup separately to activate the symlink. Install a newer local DEB to upgrade without rerunning setup, moving projects, resetting settings or restarting project daemons.

## Initial setup

`rootless-switcher setup` runs only as root from any directory, including before activation. It does not create project accounts.

1. Prompt for the base directory for new projects. Offer `/srv` initially and the saved value on subsequent runs. Enter accepts the suggestion. The setup flag `--home-base /data/projects` sets the persistent default without this question.
2. Validate absolute paths and permissions. Include creation of a missing base in the plan. Do not silently change the ownership or permissions of an existing directory.
3. Check Docker CLI, Compose, Rootless Docker prerequisites and system Docker status. List missing packages and explain possible service changes. Request consent for installation. Adding Docker's official Debian package source requires separate consent. Scope its verified key to that source.
4. Show the plan before applying changes. Refuse an existing entry at `/usr/local/bin/docker` unless it already points to this wrapper. Verify that `docker` resolves to the wrapper in the caller's PATH and the original CLI remains available.
5. Apply only necessary changes when run again.

With `--non-interactive` or no TTY, do not wait for input. Use the specified, saved or built-in base in that order. Without explicit installation consent, list missing packages and stop before making changes. The flags `--install-deps` and `--docker-repo` authorize package installation and adding the Docker source respectively for this invocation only. Never disable system Docker unattended.

## Home configuration and project selection

Root can run `docker rootless config set home-base /data/projects` from any directory. Save the default in `/etc/rootless-switcher/config.json` as `home_base`. Display it with `docker rootless config get home-base`. Use `/srv` for a missing file or key. Stop on invalid configuration or a read error.

For project creation:

- Append the project name to the saved base by default.
- `--home-base DIR` replaces the base for one project. Append the project name.
- `--home PATH` specifies the entire home. Infer a missing project name from its final component. Reject a conflicting positional name.
- Reject relative paths and simultaneous home flags before changing the system. Neither flag changes the saved default. Changes to the default affect future projects only.
- The login defaults to the final directory name. Use `--user LOGIN` for a different login.

Identify a project by combined properties without a special group. Resolve symlinks, include nested directories and compare complete path components. The command directory or explicit Compose paths must belong to a unique home registered to a non-root local user. Verify home ownership, private permissions, subordinate UID and GID allocations and a user Docker service. Check user-managed service files under the owner's credentials. Determine daemon availability separately.

For root dispatch, verify the protected extended attribute `trusted.rootless_switcher` against the UID, login and canonical home. Test filesystem support before creating an account. Ordinary callers use only their own registered home and UID without reading this privileged attribute. A custom base must keep working on subsequent calls without a flag and must not extend trust to neighboring directories.

### Compose

Account for multiple `-f` or `--file` arguments, `--project-directory` and exported `COMPOSE_FILE`. Explicit file options override the environment. Explicit selection overrides the current directory. Reject conflicting or ambiguous paths with guidance. Respect relative paths from the original directory when switching owners. When root begins outside the selected home, resolve Compose arguments before entering the project home. Never infer a project from a bind mount.

### Project listing and commands outside a project

Only root may run `docker rootless list`. Check identity before enumerating accounts. Print the project name, login and full home for each project, including custom paths and stopped daemons. Report an empty list. Hide this command from ordinary users in help, hints and wrapper completions. A direct unauthorized request must fail without project details. Keep standard commands such as `docker start site1` available for their usual purpose.

If neither the current directory nor explicit parameters select a project, warn on stderr that the wrapper only supports Rootless Docker. Suggest entering a project directory or specifying a Compose file. Only root sees the project list and the list command hint. Exit unsuccessfully without invoking Docker. A valid explicit path must work without the warning, including over SSH from the administrator's home.

## System Docker

Disabling system Docker is optional. Inspect the system `docker.service` and `docker.socket`. Warn that the system daemon runs as root, that socket access can give full control over the server, and that stopping the daemon may interrupt containers. Recommend disabling it once workloads have been migrated. Require separate confirmation with a negative default.

After confirmation, stop and disable both units and verify the outcome. Preserve Docker data and user services. On refusal or missing confirmation, continue provisioning and leave system services alone. Explain that they can be disabled manually later. When system Docker is running, install Rootless Docker as the project user with `dockerd-rootless-setuptool.sh install --force`. Ordinary commands never install packages or change system services.

## Creating project accounts

Run creation as root from any directory before attempting project selection. Reject non-root callers, existing logins and occupied paths before making changes. Adopting existing accounts is outside the first version.

```sh
docker rootless config set home-base /data/projects
docker rootless create site1
docker rootless create site2 --home-base /mnt/apps --user ci-site2
docker rootless create --home /opt/services/site3
docker rootless create site4
```

The resulting homes are `/data/projects/site1`, `/mnt/apps/site2` (login `ci-site2`), `/opt/services/site3` and `/data/projects/site4`.

Check prerequisites and obtain package installation consent as in setup. Create the account and private home. Verify subordinate IDs, group membership and isolation from the system socket. Configure Rootless Docker as the new user, enable startup without an interactive login and verify the daemon. Report completed steps and remaining recovery work after partial failure.

## SSH, CI and application sockets

Allow standard SSH sessions without chroot for Git, Docker and Compose, including CI without a TTY. World-readable system files remain visible. Set homes to mode `0700`. OS permissions must protect other projects' data and sockets even through the original Docker CLI or containers. Never disclose other projects in ordinary user diagnostics.

Support bind mounts of server-side Unix sockets or their parent directories through Docker and Compose over SSH. Sources may lie outside the home, such as under `/run/user/<uid>/`. Preserve mount arguments without expanding permissions. Account for the mapped container UID and GID. Forwarding sockets from the CI runner is outside scope.

## Acceptance checks

- Verify local DEB installation and upgrade on Debian, saved settings and continued routing without a project APT repository. Test setup defaults, custom bases, repeated runs, missing dependencies, refusal, noninteractive installation, a conflicting wrapper path and unauthorized use.
- Verify English wrapper output across locales, SSH sessions and UID changes. Compare original Docker and Compose output under the same locale.
- As root, compare the outside warning and the list, including stopped and custom-path projects. As a normal user, check refusal and omission of the list and hint. Verify that `docker start site1` still targets a container.
- Test both system Docker choices, check the privilege warning and verify that a stopped user daemon cannot trigger system fallback.
- Compare executions as root and the project owner. Cover `docker ps --format '{{json .}}'`, `docker build -f`, piped input to `docker run --rm -i`, `docker exec -it`, interruption of `docker logs -f` and nonzero exit codes. Test conflicting hosts, contexts and foreign Compose paths.
- Verify persistent and one-time home settings, mutually exclusive flags, separate login names, ambiguity, missing project properties and existing projects after a default change.
- Create two accounts. Check repeated creation and access restrictions. Verify group membership, system socket protection and inability to replace the wrapper or configuration.
- Test `docker compose up -d`, absolute and relative SSH file arguments, multiple files, conflicting selections and files outside the current project. Use [DockerU](https://github.com/LoopeyTheGreat/DockerU) only to compare scenarios. Implement this specification independently.
- From SSH without a TTY, send an actual request over a test socket mounted with Docker and Compose. Repeat outside the home. Verify denial for another account both directly and inside a container.

## Deliverables and release boundaries

Provide source, builds, tests and a [README](README.md) covering purpose, two-project examples, installation, security, administration, SSH, CI, troubleshooting, upgrades, removal and limitations. Distinguish real Rootless Docker tests from pending checks. Document access risks involving Docker sockets, the system Docker group and privileged CI credentials.

Network policy, account management beyond creation and WebSocket configuration are outside the first version. Keep the GitHub repository private until release approval. Obtain separate approval for production deployment.
