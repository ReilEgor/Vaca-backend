# Backups and monitoring

Both live in `docker-compose.ops.yml`, added to a running stack (see the comments in that file).

Give the stack its own project name (`-p vaca`) when it is not the demo: the default name is the
directory, `deployments`, which other applications on the same machine may use too. Promtail collects
the logs of the containers of its own project only.

## Backups

- Every 10 minutes all PostgreSQL databases and roles are copied to `deployments/backups/<UTC time>/`.
- Copies are kept for 72 hours (`BACKUP_KEEP_HOURS`).
- The `backup` container becomes unhealthy when no copy has succeeded for 15 minutes.

Check that the newest copy can be restored (changes nothing):

    docker compose <files> exec backup sh /scripts/restore.sh latest verify

Restore after a failure:

1. Stop everything that uses the database: `docker compose <files> stop` for the application services
   and `backup`, leaving `postgres` running.
2. `docker compose <files> run --rm --no-deps --entrypoint sh backup /scripts/restore.sh latest --yes`
3. Start the services again.

Not covered:

- The copies are on the same machine. Copy `deployments/backups/` elsewhere to survive its loss.
- Only PostgreSQL is copied: not Elasticsearch, Redis, RabbitMQ, nor a Keycloak that keeps its accounts
  inside its own container (the demo stack).
- At most 10 minutes of changes are lost. Point-in-time recovery would need WAL archiving.

## Monitoring

- Grafana http://localhost:3000, dashboard "Vaca: system state": which services are up, memory, CPU,
  goroutines, warnings and errors from the logs.
- Prometheus http://localhost:9090 reads `/metrics` of the services; Loki keeps the logs that Promtail
  collects from Docker.
- The metrics are those of the Go runtime. Request counts and response times are not measured.
- `PROMETHEUS_PORT` and `GRAFANA_PORT` move the addresses when a port is taken.
- Change the Grafana password with `GRAFANA_PASSWORD` before the machine is reachable by others.
