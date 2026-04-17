# BREAK.md: deliberate failure exercises

## What this file is, and why it exists

[RUNBOOK.md](RUNBOOK.md) shows the system working. This file shows it failing on purpose, one small thing at a time.

The idea is simple: running something successfully proves it *can* work. Breaking it in specific, controlled ways proves you understand *how* it works, and what happens when something goes wrong. For security infrastructure this matters more than usual. The moments where workload identity is actually doing its job are not the moments when things run smoothly. They are the moments when something tries to go wrong and is prevented from succeeding. You cannot see that prevention until you cause the thing it prevents.

The approach is borrowed from two places:

- **Chaos engineering**: the practice (popularised by Netflix) of deliberately injecting failures into running systems to confirm they behave the way the design promised.
- **The "break it to understand it" tradition** in the security community. You don't really understand a lock until you have seen what picking one looks like.

If you can follow the RUNBOOK without issue, you know the system *can* work. If you can predict what will happen in each exercise here before running it, and your prediction matches reality, you know *why* it works.

## How to use it

Each exercise has the same three-step shape:

1. **Predict.** Before you run anything, write down (or say out loud) exactly what you expect will happen. What will fail first? How long will it take? Will other pods be affected? What message will appear in which log?
2. **Break.** Run the command.
3. **Compare.** Check what actually happened against your prediction. The gap between them (especially when you were confident and wrong) is where your mental model needs repairing. That's where the real learning lives.

Exercises are ordered roughly from simplest to most subtle. If SPIFFE is new to you, work through them in order. If you are already experienced, skim to the ones that look least obvious and try those first.

Being wrong is expected and encouraged. The exercises are designed to expose assumptions you didn't realise you were making.

## Prerequisites

The demo from [RUNBOOK.md](RUNBOOK.md) is up and running. Specifically, the `workload-a` and `workload-b` pods each hold a distinct **SVID** (the short-lived cryptographic identity document SPIFFE issues to a workload). Your `kubectl` context should be `kind-spire-demo`, and your shell should be in the repo root so relative paths in the commands below resolve correctly. If you have not set up the demo yet, start there. Every exercise below assumes a working baseline.

---

## Break 1: Delete the ClusterSPIFFEID for workload-a

```bash
kubectl delete clusterspiffeid workload-a
```

**Predict.** How long until the workload-a pod's SVID stops rotating?
What happens when the pod tries to fetch a fresh SVID? Does its *current*
SVID stop working before its `notAfter` date?

**Watch.**
```bash
# Server entries. The workload-a entry should be reconciled away.
kubectl -n spire-server exec spire-server-0 -c spire-server \
  -- /opt/spire/bin/spire-server entry show

# Agent log on the node hosting workload-a
NODE=$(kubectl -n agents get pod -l app.kubernetes.io/name=workload-a \
  -o jsonpath='{.items[0].spec.nodeName}')
AGENT=$(kubectl -n spire-server get pod \
  -l app.kubernetes.io/name=agent \
  --field-selector spec.nodeName=$NODE \
  -o jsonpath='{.items[0].metadata.name}')
kubectl -n spire-server logs -f "$AGENT"
```

**Lesson.** Identity issuance flows from declarative policy (the CRD). A
workload cannot request an identity it has not been granted in policy.
Existing SVIDs remain valid until `notAfter`; there is no push-based
revocation. Short TTLs are what provides the defensive property instead.
This is why production SPIRE deployments run with TTLs in the minutes-to-
hours range rather than days.

**Recovery.** `kubectl apply -f workloads/clusterspiffeids.yaml`

---

## Break 2: Change the pod labels

```bash
kubectl -n agents label pod \
  -l app.kubernetes.io/name=workload-a \
  com.oricastle.workload-
```

**Predict.** Does the pod keep its SVID? The CRD's `podSelector` required
that label. Does the controller reconcile away the entry? When?

**Lesson.** Selectors are the authorization policy. A pod that no longer
matches the selector loses its claim to the identity, even though nothing
about the pod's OS-level identity changed. Identity is bound to declared
attributes that match declared policy. Ambient properties (still the same
process, same container image, same node) are irrelevant once policy
stops covering them.

---

## Break 3: Delete the workload's ServiceAccount

```bash
kubectl -n agents delete sa workload-a
kubectl -n agents delete pod -l app.kubernetes.io/name=workload-a
```

**Predict.** The deployment will try to recreate the pod. Will it get
scheduled? Can it fetch an SVID? What chain of dependencies breaks?

**Lesson.** The workload's SA is what the pod uses to authenticate to the
K8s API. The `k8s` workload attestor in the agent uses the kubelet
credential to look up the caller pod's metadata, but the pod *itself*
needs its SA to start. The SA is also part of the SPIFFE ID (via
`{{ .PodSpec.ServiceAccountName }}` in the template). SA identity is
upstream of SPIFFE identity.

---

## Break 4: Evict the SPIRE Agent from a node

```bash
# Find the agent on workload-a's node
NODE=$(kubectl -n agents get pod -l app.kubernetes.io/name=workload-a \
  -o jsonpath='{.items[0].spec.nodeName}')
AGENT=$(kubectl -n spire-server get pod \
  -l app.kubernetes.io/name=agent \
  --field-selector spec.nodeName=$NODE \
  -o jsonpath='{.items[0].metadata.name}')
kubectl -n spire-server delete pod "$AGENT"
```

**Predict.** DaemonSet will recreate the agent. In the meantime, can
workload-a still authenticate using its cached SVID? When does the CSI-
mounted socket start working again?

**Lesson.** Compromise response model. If an agent on a node is
compromised, deleting it stops new identity issuance on that node. Cached
SVIDs expire in minutes. This is the alternative to CRL/OCSP. In
production you'd pair this with a controller-level block that prevents
the agent from rejoining until you investigate.

---

## Break 5: Pod-UID selector and rescheduling

```bash
kubectl -n agents delete pod -l app.kubernetes.io/name=workload-a
# Watch the new pod come up
kubectl -n agents get pods -w
# Then exec into the NEW pod and fetch its SVID
```

**Predict.** The old registration entry was pinned to the *old* pod's UID.
The new pod has a new UID. Does it get an SVID? How fast?

**Lesson.** Controller Manager reconciles every change. When the new pod
appears, the controller notices the old entry no longer matches any pod,
creates a fresh entry pinned to the new pod UID, and pushes it to the
agent. Rotation on reschedule is automatic. No human, no ticket, no
manual entry.

---

## Break 6: Register an impostor pod

Deploy a pod in the `agents` namespace with workload-a's labels but a
different ServiceAccount:

```bash
cat <<EOF | kubectl apply -f -
apiVersion: v1
kind: ServiceAccount
metadata:
  name: impostor
  namespace: agents
---
apiVersion: v1
kind: Pod
metadata:
  name: impostor
  namespace: agents
  labels:
    app.kubernetes.io/name: workload-a
    com.oricastle.workload: "a"
spec:
  serviceAccountName: impostor
  containers:
    - name: x
      image: ghcr.io/spiffe/spire-agent:1.12.4
      command: ["/opt/spire/bin/spire-agent", "api", "watch", "-socketPath", "/spiffe-workload-api/spire-agent.sock"]
      volumeMounts:
        - name: spiffe-workload-api
          mountPath: /spiffe-workload-api
          readOnly: true
  volumes:
    - name: spiffe-workload-api
      csi:
        driver: csi.spiffe.io
        readOnly: true
EOF
```

**Predict.** The pod has the labels the CRD selector matches. Does it get
`spiffe://oricastle.demo/ns/agents/sa/workload-a`? Or a different ID? Or
nothing?

**Watch.**
```bash
# What did the controller reconcile?
MSYS_NO_PATHCONV=1 kubectl -n spire-server exec spire-server-0 -c spire-server \
  -- /opt/spire/bin/spire-server entry show
```

**Lesson.** The `spiffeIDTemplate` resolves `{{ .PodSpec.ServiceAccountName }}`
at issue time. The impostor therefore receives the SPIFFE ID
`spiffe://oricastle.demo/ns/agents/sa/impostor`, which bears its own
service account name. It does not receive workload-a's identity. The
ServiceAccountName ends up in the SPIFFE ID itself, so label-matching
alone cannot grant you someone else's identity. If the template were a
hardcoded string instead of using ServiceAccountName, the impostor would
succeed.

In production: bind the SPIFFE ID path to a strong attribute like service
account, image digest, or namespace. Avoid binding it only to mutable
pod labels, which an attacker with cluster access can set at will.

---

## Break 7: Wrong K8s audience (bad apiserver config)

If you forgot the `api-audiences: spire-server,...` in the kind config
at Step 1, `k8s_psat` attestation fails. Simulate by changing SPIRE's
expected audience via Helm values:

```bash
helm upgrade --reuse-values --namespace spire-server spire spiffe/spire \
  --set 'spire-server.nodeAttestor.k8sPsat.serviceAccountAllowList[0]=spire-server:spire-agent' \
  --set 'spire-server.nodeAttestor.k8sPsat.audience[0]=WRONG-AUDIENCE'
# Restart an agent so it re-attests
kubectl -n spire-server delete pod -l app.kubernetes.io/name=agent
kubectl -n spire-server logs -l app.kubernetes.io/name=server -c spire-server
```

**Lesson.** PSAT attestation validates the token's `aud` claim. If the
apiserver doesn't issue tokens with an audience SPIRE accepts, or SPIRE
expects an audience the apiserver won't issue, attestation fails. This
is a recurring configuration pitfall and the most common SPIRE-on-K8s
failure mode in practice.

**Recovery.** `helm upgrade ... --values helm/values-spire.yaml` to restore.

---

## Break 8: Two agents, one node, trust bundle rotation

A longer scenario worth doing once: rotate the server CA and watch agents
pick up the new trust bundle. Requires:

- Note the current CA expiry (`spire-server bundle show`)
- Force a rotation via the server API
- Watch the agent trust bundle change, then watch the SVID chain change

**Lesson.** SPIRE handles trust bundle rotation gracefully. The old and
new bundles overlap while both are active. A workload that cached the
old bundle can still verify peers until its TTL expires; by then it has
fetched the new bundle. No downtime, no "big bang" rotation day.

---

## Things to notice across all the breaks

- You never recovered by typing a secret. You recovered by re-declaring
  policy (re-applying a CRD, reconciling the controller) or by rebinding
  identity (creating a correct ServiceAccount).
- No step touched Vault, a secrets manager, a CRL, an OCSP responder,
  or a credential rotation job.
- Every failure mode has an observable signal (`kubectl describe` events,
  agent logs, controller logs, entry-show output).
- Short TTL (minutes) combined with reconciliation (controller-manager)
  is what makes this workable. Without either, this model breaks.

If you write any of these up as blog vignettes, a useful framing is
"predict, then break, then explain." The goal is to show you understand
the model well enough to break it in principled ways. Demonstrating that
it breaks is easy; predicting the exact failure mode before running the
command is what proves understanding.
