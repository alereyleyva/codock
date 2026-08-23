# Getting started

This guide assumes Codock was installed from a supported package and `codock setup` completed.
No package is published yet; current status is recorded in [release support](release-support.md).

## Prepare a Compose project

Start with an ordinary `compose.yaml`:

```yaml
services:
  frontend:
    image: nginx:alpine
    ports:
      - "8080:80"
  postgres:
    image: postgres:16
    environment:
      POSTGRES_PASSWORD: local-development-only
    volumes:
      - database:/var/lib/postgresql/data
    ports:
      - "5432:5432"

volumes:
  database:
```

Pull the images while network access is available:

```bash
docker compose pull
```

Add `codock.yaml` beside the Compose file:

```yaml
version: 1
project: payments

endpoints:
  web:
    service: frontend
    kind: http
    target_port: 80

  db:
    service: postgres
    kind: tcp
    target_port: 5432
    scheme: postgresql
```

If `compose.files` is omitted, Codock uses Compose's conventional file discovery.
To select files explicitly, list project-relative paths in order:

```yaml
compose:
  files:
    - compose.yaml
    - compose.dev.yaml
```

The manifest schema is in [`schema/codock-v1.schema.json`](../schema/codock-v1.schema.json).
Project, environment, and endpoint names use lowercase slug syntax such as `payments` or `feature-auth`.

## Start the project

Run from the project root or any child directory:

```bash
codock up
```

Codock finds the nearest ancestor `codock.yaml`, validates the effective Compose project, and leaves the source files unchanged.
The default environment is `main`.

For this example, the stable endpoints are:

```text
http://payments.dev.test
db.payments.dev.test:5432
```

Find them without inspecting Docker's temporary host ports:

```bash
codock ps
codock endpoint web --format url
codock endpoint db --format address
```

Use normal clients:

```bash
curl --fail http://payments.dev.test
psql -h db.payments.dev.test -p 5432 -U postgres
```

Codock does not add credentials to endpoint output.
The PostgreSQL password remains project-owned.

## Run another environment

Use a separate project copy or worktree with the same project slug:

```bash
codock up --env feature-auth
codock endpoint db --env feature-auth --format address
```

The database address becomes `db.feature-auth.payments.dev.test:5432`.
The `main` environment keeps its own Compose project and data.

## Stop safely

```bash
codock down --env feature-auth
```

Normal down removes active services and endpoints but preserves named volumes, bind mounts, external volumes, identity, and endpoint allocation.
A later `codock up --env feature-auth` reuses the stable endpoint.

`codock down --volumes` is destructive.
Read [data safety](security.md#data-safety) before using it.

See the complete [command reference](commands.md) and [troubleshooting guide](troubleshooting.md).
