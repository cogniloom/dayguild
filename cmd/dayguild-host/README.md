# Hosted API-key pool

Run this target in a dedicated Linux container only. It accepts hosted API-key jobs and will never initiate subscription login. The coordinator authenticates claims at `POST /guild/host/claim` on a public HTTPS origin. It sends events to `POST /guild/worker/event` with the worker credential for that job. The gateway must authorize the user, provide their API key in the response and include bounded conversation context instead of a thread ID. Turn off gateway and proxy body/header logging.

Use a separate root-owned, read-only host credential file with mode 0400. Do not mount user volumes, a host home directory, the Docker socket or provider keys. Example from the Dayguild source directory after setting `DAYGUILD_URL` and `HOST_SECRET` to the public origin and the absolute host-secret path

```sh
docker build --target host -f cmd/dayguild-worker/Dockerfile -t dayguild-host:local .
docker run --name dayguild-host --init --restart unless-stopped \
  --read-only --security-opt no-new-privileges --cap-drop ALL \
  --cap-add SETUID --cap-add SETGID --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add KILL \
  --pids-limit 256 --cpus 2 --memory 2g --ulimit core=0 \
  --tmpfs /run/dayguild:rw,noexec,nosuid,nodev,size=256m,mode=0711 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=128m,mode=1777 \
  --mount type=bind,source="${HOST_SECRET}",target=/run/secrets/host,readonly \
  -e DAYGUILD_URL -e DAYGUILD_HOST_SLOTS=2 dayguild-host:local
```

`DAYGUILD_HOST_TOKEN_FILE` defaults to `/run/secrets/host` in the image. One slot is the default, with a hard maximum of four. The coordinator uses container root to create private per-job state on tmpfs, drop each child to a dedicated slot UID, terminate the owned process group and clean up before reuse. The child receives a minimal environment, ephemeral Codex API authentication through stdio, read-only tool policy, no network-enabled command sandbox and no automatic approvals. All requests use fresh state. Do not add local tools, project mappings, hooks or plugins. Use separate containers or VMs for stronger isolation. Process UIDs alone are not VM boundaries.

Keep host swap disabled or encrypted. Restrict container egress to Dayguild and required OpenAI services. Run a synthetic hosted job with isolated staging credentials before rollout, confirm per-slot UID separation and verify that the tmpfs job directory disappears after success, conflict and timeout. Empty the tmpfs by recreating the container after abnormal supervisor termination.
