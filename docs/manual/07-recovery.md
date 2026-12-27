# Fault isolation

## Installation and startup failures

Work from the first observation that fails. Record the OS, architecture, expected install method and the command path before changing anything. Use the same user who performed the installation.

| Symptom | Check | Corrective action |
| --- | --- | --- |
| Command not found | Was a ZIP or tar archive extracted manually? | Run the bundled launcher. A manual install creates no short command. |
| Windows cannot resolve dayguild | Open a fresh PowerShell and inspect `Get-Command dayguild -All`. | Check the user Path and bin directory. Reinstall the full package if needed. |
| Bash installer reports another command exists | Inspect `readlink "$HOME/.local/bin/dayguild"` and its owner. | Preserve the unrelated file. Use a manual install in a separate directory. |
| Checksum failed | Verify architecture, filename and script date. | Download the script and package again together. Stop if the mismatch repeats. |
| Codex is missing or damaged | Check the adjacent executable or Windows engine tree. | Extract a complete verified archive into a new directory. Never substitute individual binaries. |
| Startup stopped after moving the app | Check the recorded absolute path in the startup service. | Disable the old entry, open the new launcher and verify the pairing. |
| Studio requires an interactive terminal | Check whether stdin and stdout are attached to a terminal. | Open Terminal or PowerShell and run `dayguild studio` there. |
| Linux desktop does nothing | Run the launcher from a terminal to see the error. | Check file permissions, desktop tools and local execution policy. Use headless pairing if there is no display. |

**Safe isolation** · After active work finishes, run `dayguild autostart disable` and stop any independent foreground copies. Run `dayguild resume` from the verified installation. Check the connection after closing the terminal.

## Connection and job failures

### No current pairing

Check the OS user, build channel, private profile directory and any Docker volume. An empty home on a new computer has no saved pairing. Revoke a retired device in Dayguild before authorizing a replacement. A worker rejected by the gateway stops. Repeated restarts cannot restore a revoked credential.

### Authorized but offline

1. Confirm power and network connectivity. Check the service and run `dayguild resume` if needed.
2. Watch for `Dayguild Connect is running in the background.` If repeated messages say `Dayguild unavailable. Retrying claim.`, verify HTTPS connectivity, the trusted origin and proxy timeouts. Do not expose a listening port.
3. Check connectivity again after the next retry. A worker is shown online when last seen within 45 seconds. Repeated 429 responses can indicate overlapping workers.

### Assignment has no visible result

| Observation | Recovery |
| --- | --- |
| No matching run | Verify the active Guild and the person who made the assignment. Check that the task is open and the resource was newly added as an agent. |
| Blocked on connection | Check the assigning member’s pairing and provider sign-in. Enable background work and save. Assignments waiting for their first turn resume automatically. |
| Retry scheduled | Open **Dawn → Activity & assignments → Automatic recovery**. A verified failure before tool execution can retry after 30 seconds, two minutes and ten minutes within the eight-turn limit. |
| Connect needs repair | Reinstall the current bundle and resume Connect. The paired computer must be online and healthy for recovery. |
| Waiting for input | Answer the active question inside the run. Refresh if the request changed. |
| Task version changed | Reopen the current record and compare scope, permissions and assignees. Retry only after resolving the conflict. |
| Uncertain or heartbeat lost | Inspect task history, comments, output and local proposals. Confirm work is missing before retrying. |
| Review never closes | Verify the project has a status in the done category and that required fields and transitions allow completion. |

For a problematic retry, choose **Run settings & retry**, inspect model availability and submit once. Preserve the task reference and approximate time for support.

## Local service recovery

### Docker cannot allocate a network

If startup reports `all predefined address pools have been fully subnetted`, the image may have built successfully while network creation failed. Check `docker compose ps` and the deployment’s address plan. Do not prune other applications’ networks.

In the rehearsal, an unused subnet in the following `compose.override.yaml` allowed the isolated project to start. Substitute an available, non-overlapping subnet for your host and VPN. Merge with any existing override instead of replacing it.

```yaml
networks:
  default:
    ipam:
      config:
        - subnet: 10.218.254.224/28
```

Run `bash scripts/up.sh` again. Verify `docker compose ps` and the exact loopback origin. If port 7080 is in use, resolve that conflict without exposing the board on another network.

### App starts but sign-in or data fails

| Symptom | Diagnostic |
| --- | --- |
| Origin is not allowed | Use `http://localhost:7080` for the local Compose setup. On hosted instances compare the proxy host and configured origin. |
| Invalid or missing key | Stop the app. Locate the original matching key set and configuration. Do not regenerate keys over existing data. |
| Unexpectedly empty board | Confirm the Compose project name and named volume. Stop before editing. Inspect the recovery manifest. |
| Identity exchange expired | Begin a new sign-in. Check the callback origin and whether Accounts restarted mid-flow. |
| New Connect links return 410 | Close old tabs. Start one new request and approve it while the intended runner stays online. |

**Escalation** · Send a sanitized reproduction, component, version, timestamp with time zone, expected result and observed error to [Dayguild support](mailto:hello@teraniq.com). Remove private task text, profile files, full URLs, codes, cookies and keys. Use the [security reporting procedure](https://github.com/cogniloom/dayguild/security/policy) for sensitive reports.
