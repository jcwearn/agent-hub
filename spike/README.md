# Phase 0 spike

Throwaway code to answer the Phase 0 questions in `docs/plans/agent-hub/plan.md` before any real
code is written. Results go in `docs/plans/agent-hub/spike-findings.md`. Delete this directory once
Phase 2 replaces it.

```
base/
  agent-host/   one Claude Agent SDK session over HTTP + SSE, with a bare test page at /
  cred-proxy/   swaps a placeholder credential for the real OAuth token (experiment B)
  setup.sh      init container: installs the SDK and gh, clones agent-config, makes fixture repos
overlays/
  direct/       experiment A: token mounted into the agent container as a file
  proxy/        experiment B: token only in the cred-proxy sidecar
```

The pod runs under Pod Security `restricted`, as uid 1000 with a read-only root filesystem, and
has no ServiceAccount token. `HOME` and the workspace live on the PVC, so sessions and checkouts
survive restarts. It is not deployed by Flux, and it has no NetworkPolicy and no auth: reach it
only through `kubectl port-forward`.

## Run it

```sh
# 1. Namespace, PVC, ConfigMaps, Deployment (the pod waits in ContainerCreating for the secret)
kubectl apply -k spike/overlays/direct

# 2. The spike's own token from `claude setup-token`, read without echoing it
read -rs T && printf %s "$T" | kubectl -n agent-hub-spike create secret generic agent-hub-spike-claude --from-file=token=/dev/stdin; unset T

# 3. Wait for it, then open http://localhost:8080
kubectl -n agent-hub-spike rollout status deploy/agent-host --timeout=10m
kubectl -n agent-hub-spike port-forward deploy/agent-host 8080
```

The first start is slow: the init container downloads the SDK's native Claude binary (about 400 MB
unpacked) into an emptyDir on every pod start.

Switch experiments with `kubectl apply -k spike/overlays/proxy` (and back). The Deployment uses
`Recreate`, so the old pod stops first and the PVC is reused, which doubles as the resume test.

Logs: `kubectl -n agent-hub-spike logs deploy/agent-host -c setup` (init), `-c agent-host`, and
`-c cred-proxy` (experiment B; one line per upstream request, no headers or bodies).

Tear down: `kubectl delete namespace agent-hub-spike`. With `onDelete: delete` on the class, this
also removes the workspace directory on TrueNAS.

## Checklist

Work through `docs/plans/agent-hub/spike-findings.md` top to bottom and fill in each result. Never
ask the agent to print the token itself. The env check lists variable *names* only.
