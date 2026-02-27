# dev-agent

`dev-agent` is a root-run Go daemon for VM nodes that exposes a local REST API to manage systemd units.

## Features

- `POST /v1/units/{unit}/start`
- `POST /v1/units/{unit}/stop`
- `POST /v1/units/{unit}/restart`
- `GET /v1/units/{unit}/status`
- `GET /v1/jobs/{job_id}`
- `GET /healthz`
- `GET /metrics` (when enabled)

Mutating actions are asynchronous and return job IDs. Job state is in-memory only.

## Build

```bash
go mod tidy
go build -o dev-agent ./cmd/dev-agent
```

## Run

```bash
./dev-agent -config ./deploy/config.example.yaml
```

Environment overrides:

- `DEV_AGENT_HTTP_BIND_ADDRESS`
- `DEV_AGENT_SYSTEMCTL_COMMAND_TIMEOUT`
- `DEV_AGENT_JOBS_MAX_PER_UNIT_QUEUE`
- `DEV_AGENT_JOBS_MAX_TOTAL_JOBS`
- `DEV_AGENT_JOBS_RETENTION`
- `DEV_AGENT_LOG_LEVEL`
- `DEV_AGENT_METRICS_ENABLED`

## API examples

```bash
curl -sS http://127.0.0.1:8080/healthz
curl -sS -X POST http://127.0.0.1:8080/v1/units/sshd.service/restart
curl -sS http://127.0.0.1:8080/v1/units/sshd.service/status
curl -sS http://127.0.0.1:8080/v1/jobs/<job_id>
```

## Install as systemd service

```bash
sudo install -m 0755 ./dev-agent /usr/local/bin/dev-agent
sudo install -d /etc/dev-agent
sudo install -m 0644 ./deploy/config.example.yaml /etc/dev-agent/config.yaml
sudo install -m 0644 ./deploy/dev-agent.service /etc/systemd/system/dev-agent.service
sudo systemctl daemon-reload
sudo systemctl enable --now dev-agent
```

## Security note

v1 is intentionally local-only by default (`127.0.0.1`) and does not include API authentication. The service is expected to run as root.
