# Troubleshooting

Start with:

```bash
codock doctor
```

Use `codock doctor --json` when attaching the result to an issue.
The report should name the failed resource, impact, and next action without exposing project credentials or temporary Docker bindings.

## The CLI cannot reach the daemon

Confirm that Codock was installed as one package and setup ran as the same user:

```bash
codock setup
```

On macOS, inspect the per-user service:

```bash
launchctl print "gui/$(id -u)/com.codock.daemon"
```

On Linux with systemd, inspect it with:

```bash
systemctl --user status codock.service
```

If the service manager is unavailable, `codock daemon run` provides a foreground development fallback.
Do not run the daemon as root and do not broaden socket permissions.

On macOS, a source-development LaunchAgent may not inherit the terminal's privacy access to projects under `Desktop`, `Documents`, or `Downloads`.
Use the foreground fallback for those projects, move a disposable validation copy outside protected folders, or grant access to the eventual signed app through normal macOS privacy controls.
Do not grant broad filesystem access to the privileged helper; it does not read project source.

## Docker or Compose fails checks

Check the active context and versions:

```bash
docker context show
docker version
docker compose version
```

Start Docker and select a local Unix-socket context.
Engine 28.0.0 and Compose 2.24.4 are the minimums.
Rootless Docker is reported as a warning until canonical listeners are verified on that host.

## No manifest is found

Run `codock up`, `down`, or `endpoint` inside a directory that has `codock.yaml` in it or in an ancestor.
The filename is exact and the nearest ancestor wins.

The manifest requires `version`, `project`, and at least one endpoint.
Check it against [`schema/codock-v1.schema.json`](../schema/codock-v1.schema.json) and the [getting-started example](getting-started.md#prepare-a-compose-project).

## Compose validation fails

Run the same source project through Compose first:

```bash
docker compose config
```

Then fix the exact field reported by Codock.
Common blockers are a missing endpoint service, host networking, a global `container_name`, a globally named or external network, a global volume name, or a wildcard or non-loopback host publication that Codock does not manage.

Compose control files reached through `include`, `extends.file`, or interpolation environment-file settings must stay beneath the project root.
Codock rejects symlinks, parent traversal, dynamic paths, and source changes during capture.

## An environment is degraded

`degraded` means at least one endpoint works and at least one requested service or endpoint does not.
`codock up` exits `3` in this state.

Run `codock doctor`, then inspect stable state with:

```bash
codock ps
```

Use normal `docker ps`, `docker inspect`, and `docker logs` for project containers.
Do not edit generated overrides or replace Docker's temporary host bindings by hand.

## A stable endpoint does not connect

Check that the environment is tracked and the endpoint is available:

```bash
codock ps
codock endpoint web --format url
codock doctor
```

Port `127.0.0.1:80`, the endpoint's canonical TCP port, or the managed loopback address may be occupied.
A VPN may also overlap the local route.
Stop the confirmed conflicting listener or disconnect the suspected VPN, then rerun `codock doctor` and `codock up`.

Do not substitute a LAN address.
Codock does not support LAN exposure in this release.

## A project moved or was deleted

Select its retained logical identity without manifest discovery:

```bash
codock down --project payments --env main --forget
```

Source-less cleanup preserves volumes and requires exact current ownership labels.
It refuses `--volumes` because the Compose source cannot be validated.
If ownership is ambiguous, follow the reported manual action rather than deleting by name.

## A destructive down was refused

`codock down --volumes` preserves data when source or ownership cannot be verified.
Restore the original validated project source and Docker context, then retry only if deletion is still intended.

Do not relabel a volume to force deletion.
Back it up, inspect it independently, and remove it with Docker only after you establish ownership yourself.

## Uninstall Codock

First record retained environments and Compose project names:

```bash
codock ps --json
```

Stop any environments you no longer want running.
Normal down preserves their data:

```bash
codock down --env main
```

Then remove Codock-owned host integration:

```bash
codock uninstall
```

Run uninstall as the enrolled normal user while the package-owned helper is still installed.
Do not remove package files first.

Uninstall stops the user service and data-plane processes, removes private runtime and receipt-matched generated or host artifacts, and reports preserved project data.
It does not delete project source, bind mounts, external volumes, or retained named volumes.

If uninstall is interrupted, run the same command again.
If it reports a modified or ambiguous artifact, review the exact resource and remediation it prints.
Do not delete a whole hosts file, state directory, or Docker volume to clear one residual item.

After `codock uninstall` reports completion, remove the package payload.

On Ubuntu or Debian:

```bash
sudo apt remove codock
sudo rm -f /etc/apt/sources.list.d/codock.list
sudo rm -f /usr/share/keyrings/codock-archive-keyring.gpg
sudo apt update
```

The source and keyring paths above will become final when the repository is published.
APT refuses removal while Codock enrollment or runtime receipts remain.
Use `sudo apt purge codock` only when you also want APT to remove empty package state directories.
If the installed helper cannot complete uninstall, reinstall the same package and retry.
When the repository retains an earlier package, APT can also downgrade without removing receipts:

```bash
sudo apt install --reinstall codock
sudo apt install --allow-downgrades codock=<known-good-version>
codock uninstall
```

Do not delete the receipts to bypass the package guard.

On macOS:

```bash
sudo /usr/local/libexec/codock-uninstall-package
```

The macOS removal command refuses to continue while helper receipts or its socket remain.
It also refuses modified payloads; reinstall the same package before retrying.
If `/usr/local/bin/codock` was repurposed, move that file or link aside first.
After verification it removes only the fixed package paths.

To run preserved data without Codock, use the original Compose files and the recorded project name:

```bash
docker compose --project-name <compose_project_name> up -d
```

Codock never requires generated overrides for this escape hatch.

See [security and data safety](security.md) and the [command reference](commands.md).
