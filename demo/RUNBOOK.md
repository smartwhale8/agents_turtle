# RUNBOOK: SPIRE production-shaped demo on kind

## What this is

A hands-on walkthrough that stands up a working SPIFFE/SPIRE deployment on your
own machine, one step at a time, with narration explaining *what is happening*
and *why* at each step. If you read [docs/CONCEPTS.md](../docs/CONCEPTS.md)
first, this document is where the concepts become a running system you can
poke at.

You do not need to be a Kubernetes specialist to follow it. You do need to
have a few pieces of standard open-source tooling installed (see
Prerequisites below). Commands are copy-pasteable. Each step explains the
*why* in plain English before the *what*. If something breaks, the
[BREAK.md](BREAK.md) file has a "things that commonly go wrong" section at
the end.

**What "production-shaped" means here.** Every component in this demo (the
SPIRE Server, the SPIRE Agent, the Controller Manager, the CSI driver, the
attestation plugins) is the same software deployed the same way by large
organisations running workload identity in production. The topology is
smaller: fewer replicas, no external Certificate Authority chain, a single
local Kubernetes cluster. Those are capacity choices rather than correctness
shortcuts. You can deploy the same configuration to a cloud Kubernetes
cluster, scale it up, and the mechanism does not change.

**What it costs: nothing.** No cloud account, no API keys to order, no paid
services, no pre-shared secrets. Everything runs inside Docker on your
laptop via [kind](https://kind.sigs.k8s.io), a tool that spins up
lightweight Kubernetes clusters as Docker containers.

## Components (and what each one does in plain English)

| Component | What we run here | What it does | Production equivalent |
|---|---|---|---|
| Cluster | `kind` with 3 nodes (1 control plane + 2 workers) | The Kubernetes cluster itself. "Nodes" are the machines pods run on; here they are Docker containers pretending to be machines. | EKS/GKE/AKS/self-managed Kubernetes |
| SPIRE Server | one instance, SQLite database | The central trust authority. Holds the registration entries and signs SVIDs. | Three replicas, a proper database like Postgres, chained to an external Certificate Authority |
| SPIRE Agent | one per node, running as a DaemonSet | The local helper on every machine. Attests workloads and hands them their SVIDs. | Identical |
| Controller Manager | runs alongside the Server | Watches the ClusterSPIFFEID configuration you write (in YAML, committed to git) and syncs it into the Server as registration entries. | Identical |
| SPIFFE CSI Driver | per-node pod | Projects the Workload API socket into each workload pod so the pod can talk to the Agent without extra configuration. | Identical |
| Node Attestor | `k8s_psat` | The method SPIRE uses to decide whether a freshly-starting Agent is running on a legitimate machine. PSAT stands for "Projected Service Account Token," a short-lived token Kubernetes itself hands to every pod. | Identical |
| Workload Attestor | `k8s` plug-in | The method SPIRE uses to identify which pod a workload belongs to, by asking the Kubernetes kubelet on that node. | Identical |
| Identity policy | `ClusterSPIFFEID` Custom Resources in YAML | The declarative "who gets which SPIFFE ID" rules, written in YAML and committed to git alongside the rest of your configuration. | Identical |

If any of the terms in the second column are new, Section 3 of
[CONCEPTS.md](../docs/CONCEPTS.md) covers them with diagrams.

## Prerequisites

- **Docker Desktop** running (or another Docker-compatible daemon like OrbStack or Rancher Desktop). Docker is the engine that runs the kind cluster nodes as containers.
- **`kind`, `kubectl`, and `helm`** installed and on your PATH:
  - `kind` spins up local Kubernetes clusters as Docker containers. Install: https://kind.sigs.k8s.io/docs/user/quick-start/
  - `kubectl` is the standard Kubernetes command-line tool. Install: https://kubernetes.io/docs/tasks/tools/
  - `helm` is the Kubernetes package manager; it is what installs SPIRE from the official chart. Install: https://helm.sh/docs/intro/install/
- **A bash-compatible shell.** On macOS and Linux, the default shell is fine. On Windows, use Git Bash (bundled with [Git for Windows](https://git-scm.com/download/win)).
- **A Windows-specific gotcha**: if you are using Git Bash on Windows, prefix every `kubectl exec` command that runs a binary inside a SPIRE container with `MSYS_NO_PATHCONV=1`. Git Bash will otherwise try to helpfully translate Unix-style paths like `/opt/spire/bin/...` into Windows paths and the command will fail. Commands in this runbook already include the prefix where needed.

## Step 0: the architecture

```
                       kind-spire-demo cluster
  ┌─────────────────────────────────────────────────────────────┐
  │                                                             │
  │   ┌───────────────┐        ┌──────────────────────────┐     │
  │   │  SPIRE Server │◄───────┤ SPIRE Controller Manager │     │
  │   │  StatefulSet  │  watch │ (reconciles              │     │
  │   │  (server-0)   │  CRDs  │  ClusterSPIFFEID→entry)  │     │
  │   └───────┬───────┘        └──────────────────────────┘     │
  │           │ node attestation (k8s_psat: SA token           │
  │           │                   → TokenReview API)            │
  │   ┌───────▼───────┐  DaemonSet (one per node)               │
  │   │  SPIRE Agent  │                                         │
  │   │  (per node)   │◄─ Workload API socket ─┐                │
  │   └───────────────┘                        │ projected via  │
  │                                            │ csi.spiffe.io  │
  │                                     ┌──────▼───────┐        │
  │                                     │ mtls-client  │        │
  │                                     │  pod         │        │
  │                                     └──────┬───────┘        │
  │                                            │ mTLS, each     │
  │                                            │ side verifies  │
  │                                            │ the other's    │
  │                                            │ SPIFFE ID      │
  │                                     ┌──────▼───────┐        │
  │                                     │ mtls-server  │        │
  │                                     │  pod         │        │
  │                                     └──────────────┘        │
  └─────────────────────────────────────────────────────────────┘
```

Trust domain: `spiffe://oricastle.demo`. This is the "organisation boundary" name; in a real deployment it would be your own company's domain. For this demo everything sits inside one trust domain. Federation across trust domains is a later topic.

## Step 1: Create the cluster

```bash
cd demo
kind create cluster --config cluster/kind-config.yaml
kubectl get nodes
```

**Plain-English version of what just happened**: you told `kind` to boot a
small Kubernetes cluster on your laptop, using a custom configuration file.
It launched one "control plane" node (the brain of the cluster) and two
"worker" nodes. Each is a Docker container, although from Kubernetes' own
perspective they are full machines. Once `kubectl get nodes` shows all three
in the `Ready` state, you have a real Kubernetes cluster running locally.

**Why the custom config file matters.** The cluster configuration enables
three specific flags on the Kubernetes API server: `service-account-issuer`,
`service-account-jwks-uri`, and `api-audiences`. Without these, the
Kubernetes API will not mint the short-lived service account tokens SPIRE
needs for node attestation (the `k8s_psat` method from the Components
table). This is one of those "obvious in retrospect" traps: SPIRE happily
deploys without these flags, attestation silently fails, and every Agent
crashes with a cryptic error. Setting them upfront saves an hour of
debugging.

**What you should see.**

```console
$ kubectl get nodes -o wide
NAME                       STATUS   ROLES           AGE     VERSION   INTERNAL-IP   CONTAINER-RUNTIME
spire-demo-control-plane   Ready    control-plane   30s     v1.35.0   172.27.0.2    containerd://2.2.0
spire-demo-worker          Ready    <none>          15s     v1.35.0   172.27.0.3    containerd://2.2.0
spire-demo-worker2         Ready    <none>          15s     v1.35.0   172.27.0.4    containerd://2.2.0
```

Three nodes, all `Ready`. The `CONTAINER-RUNTIME` column shows `containerd`. This is the same Kubernetes API running in large-scale production, with fewer machines.

## Step 2: Install SPIRE CRDs, then the SPIRE stack

```bash
helm repo add spiffe https://spiffe.github.io/helm-charts-hardened/
helm repo update

# CRDs first. Order matters: ClusterSPIFFEID CRDs must exist before the
# controller manager can reconcile them.
helm upgrade --install --create-namespace \
  --namespace spire-mgmt \
  spire-crds spiffe/spire-crds --version 0.5.0

helm upgrade --install --create-namespace \
  --namespace spire-server \
  spire spiffe/spire --version 0.28.4 \
  --values helm/values-spire.yaml

kubectl -n spire-server get pods -w  # Ctrl-C when all pods Ready
```

**Plain-English version of what just happened**: you installed SPIRE. The
three commands above did the following:
1. Told Helm (the Kubernetes package manager) where to find the SPIFFE
   project's official charts.
2. Installed the *custom resource definitions* (CRDs): the schemas for
   things like `ClusterSPIFFEID` that tell Kubernetes "this new kind of
   configuration object exists and here is what it looks like." These have
   to be installed before anything tries to use them.
3. Installed the full SPIRE stack: the Server, the Agents (one per node),
   the Controller Manager that reconciles CRDs, the CSI driver that
   projects the Workload API socket into pods, and an OIDC Discovery
   Provider for cloud federation (used later).

**Why this chart specifically.** `spiffe/helm-charts-hardened` is maintained
by the SPIFFE project itself. Its defaults are already production-sane:
containers run as non-root, with read-only root filesystems, and appropriate
NetworkPolicies are created automatically. Our `values-spire.yaml` only
overrides three things: the trust domain name, the cluster name, and the
server replica count (one for local, versus three for production). Nothing
in the security posture is weakened.

**What you should see.**

```console
$ kubectl -n spire-server get all
NAME                                                       READY   STATUS    RESTARTS   AGE
pod/spire-agent-6hwwn                                      1/1     Running   0          1m
pod/spire-agent-7m8w6                                      1/1     Running   0          1m
pod/spire-agent-rvl22                                      1/1     Running   0          1m
pod/spire-server-0                                         2/2     Running   0          1m
pod/spire-spiffe-csi-driver-772v6                          2/2     Running   0          1m
pod/spire-spiffe-csi-driver-d9ktx                          2/2     Running   0          1m
pod/spire-spiffe-oidc-discovery-provider-c47dbdfb4-56gcx   2/2     Running   0          1m

NAME                                           TYPE        CLUSTER-IP      PORT(S)   AGE
service/spire-controller-manager-webhook       ClusterIP   10.96.185.158   443/TCP   1m
service/spire-server                           ClusterIP   10.96.161.73    443/TCP   1m
service/spire-spiffe-oidc-discovery-provider   ClusterIP   10.96.83.236    443/TCP   1m

NAME                                     DESIRED   CURRENT   READY   AGE
daemonset.apps/spire-agent               3         3         3       1m
daemonset.apps/spire-spiffe-csi-driver   2         2         2       1m

NAME                            READY   AGE
statefulset.apps/spire-server   1/1     1m
```

The pieces:

- `spire-server-0`: one pod running two containers, the SPIRE Server itself (the signing authority) and the Controller Manager (the thing that watches ClusterSPIFFEIDs).
- `spire-agent-*`: three pods, one per node (that is the DaemonSet).
- `spire-spiffe-csi-driver-*`: the CSI drivers that make the Workload API socket available to pods on each worker node.
- `spire-spiffe-oidc-discovery-provider-*`: exposes a JWKS endpoint so cloud providers can federate SPIFFE identities into their own IAM systems. Unused today, worth knowing exists.

## Step 3: Look at the built-in identities

```bash
MSYS_NO_PATHCONV=1 kubectl -n spire-server exec spire-server-0 -c spire-server \
  -- /opt/spire/bin/spire-server entry show
```

**What this command does**: it asks the running SPIRE Server to list every
*registration entry* it currently holds. Remember, a registration entry is
a rule of the form "workload with these attested properties gets this SPIFFE
ID." Before you deploy your own workloads, you might expect this list to be
empty. It isn't, and the reason is worth pausing on.

**What you should see** (at this point, with no user workloads deployed yet):

```console
Found 1 entry
Entry ID         : spire-demo.f5099d1f-59e8-4ddf-b203-eafdef2156e9
SPIFFE ID        : spiffe://oricastle.demo/ns/spire-server/sa/spire-spiffe-oidc-discovery-provider
Parent ID        : spiffe://oricastle.demo/spire/agent/k8s_psat/spire-demo/b8d23616-dcf4-400f-bd11-3d9e7e4693e6
Revision         : 0
X509-SVID TTL    : default
JWT-SVID TTL     : default
Selector         : k8s:pod-uid:1598238d-f63b-49ac-9bdd-7d1811e291da
DNS name         : oidc-discovery.oricastle.demo
DNS name         : spire-spiffe-oidc-discovery-provider
DNS name         : spire-spiffe-oidc-discovery-provider.spire-server
DNS name         : spire-spiffe-oidc-discovery-provider.spire-server.svc
DNS name         : spire-spiffe-oidc-discovery-provider.spire-server.svc.cluster.local
Hint             : oidc-discovery-provider
```

One entry already exists, for the OIDC Discovery Provider the hardened
chart deployed as part of SPIRE. The parent ID (the ID of whichever SPIRE
Agent will attest this workload) follows a consistent pattern:

```
spiffe://oricastle.demo/spire/agent/k8s_psat/spire-demo/<node-uuid>
```

**Why this matters: the first attestation success.** Each node's SPIRE
Agent has already successfully node-attested itself to the Server, using
`k8s_psat`. It did this by presenting a short-lived service account token
the Kubernetes API server issued to it; the SPIRE Server called Kubernetes's
own `TokenReview` endpoint to confirm the token was genuine. Once that
happened, the Server issued each Agent its own SPIFFE ID, encoding:
- `k8s_psat`: the attestation method used
- `spire-demo`: the cluster name
- `<node-uuid>`: the stable Kubernetes-assigned ID of the specific node

The bottom turtle has already been dissolved, live, in your cluster. No join
tokens were copied anywhere. No shared secrets exist. The Kubernetes API
server is the attestation authority, and every token presented was
cryptographically validated by Kubernetes itself.

## Step 4: Deploy the sample workloads

Before the first apply, build the workload container images and load them
into the kind cluster. kind does not pull local images by default, so this
step is needed once (and any time you change the code):

```bash
./scripts/build-and-load.sh
```

This compiles two tiny Go binaries (`mtls-server` and `mtls-client`) inside
a multi-stage Docker build, produces distroless non-root images, and loads
both into every kind node. The Go source lives in `code/mtls/`.

Now apply the workload manifests:

```bash
kubectl apply -f workloads/namespace.yaml
kubectl apply -f workloads/clusterspiffeids.yaml
kubectl apply -f workloads/mtls-server.yaml
kubectl apply -f workloads/mtls-client.yaml
kubectl -n agents get pods -o wide
```

**What you should see** (after a few seconds for images to start):

```console
$ kubectl -n agents get pods -o wide
NAME                           READY   STATUS    RESTARTS   AGE   IP           NODE
mtls-client-767dcb48bb-nkkts   1/1     Running   0          10s   10.244.1.7   spire-demo-worker
mtls-server-85b7fcf55f-xxtlr   1/1     Running   0          10s   10.244.1.6   spire-demo-worker
```

**What just got deployed**: two small applications (`mtls-server` and
`mtls-client`), each running in its own pod in the `agents` namespace.
Each one has a distinct Kubernetes *service account* (think of service
accounts as a pod's local username) and distinct labels. Look at the pod
manifests and you will see what is absent: no environment variable holding
an API key, no Secret volume holding a credential, no bearer token
anywhere. The only unusual thing mounted into each pod is a Unix domain
socket (`csi.spiffe.io` at `/spiffe-workload-api`), projected by the SPIFFE
CSI driver.

We also deployed two `ClusterSPIFFEID` resources, one per workload. Each
one is a short YAML file saying "any pod with these labels gets this
SPIFFE ID." They look like this (simplified):

```yaml
spiffeIDTemplate: 'spiffe://{{ .TrustDomain }}/ns/{{ .PodMeta.Namespace }}/sa/{{ .PodSpec.ServiceAccountName }}'
podSelector:
  matchLabels:
    app.kubernetes.io/name: mtls-server
    com.oricastle.workload: "mtls-server"
```

This is the entire identity policy for `mtls-server`. The template
substitutes values from each matching pod's metadata: the
`ns/agents/sa/mtls-server` suffix of the resulting SPIFFE ID is derived
from the pod's namespace and service account. Identities stay consistent
even as pods come and go.

## Step 5: See the CRD to entry reconciliation

```bash
kubectl get clusterspiffeid mtls-client mtls-server

MSYS_NO_PATHCONV=1 kubectl -n spire-server exec spire-server-0 -c spire-server \
  -- /opt/spire/bin/spire-server entry show
```

**What you should see**: the list now includes entries for
`mtls-client` and `mtls-server`, alongside the built-in OIDC entry from
Step 3. Two new entries have been auto-reconciled from your CRDs:

```console
Found 3 entries

Entry ID         : spire-demo.a6a14cc9-3cb1-44b9-b934-36c3307938b1
SPIFFE ID        : spiffe://oricastle.demo/ns/agents/sa/mtls-client
Parent ID        : spiffe://oricastle.demo/spire/agent/k8s_psat/spire-demo/b8d23616-dcf4-400f-bd11-3d9e7e4693e6
Selector         : k8s:pod-uid:bd51e0a7-e1e3-42e9-a0c5-53c2064286e6

Entry ID         : spire-demo.c4808b50-36e1-4e49-ab70-ce271b36000e
SPIFFE ID        : spiffe://oricastle.demo/ns/agents/sa/mtls-server
Parent ID        : spiffe://oricastle.demo/spire/agent/k8s_psat/spire-demo/b8d23616-dcf4-400f-bd11-3d9e7e4693e6
Selector         : k8s:pod-uid:aa49b557-f410-4b47-bc59-8862d5089d8f

Entry ID         : spire-demo.f5099d1f-59e8-4ddf-b203-eafdef2156e9
SPIFFE ID        : spiffe://oricastle.demo/ns/spire-server/sa/spire-spiffe-oidc-discovery-provider
Parent ID        : spiffe://oricastle.demo/spire/agent/k8s_psat/spire-demo/b8d23616-dcf4-400f-bd11-3d9e7e4693e6
Selector         : k8s:pod-uid:1598238d-f63b-49ac-9bdd-7d1811e291da
...
```

(Output abbreviated. Each entry includes `Revision`, `X509-SVID TTL`, and
`JWT-SVID TTL` fields as well.)

**What happened behind the scenes**: the SPIRE Controller Manager watched
the `ClusterSPIFFEID` resources you applied in Step 4. For each one, it
looked for pods in the cluster matching the `podSelector` labels, rendered
the `spiffeIDTemplate` against each matching pod's metadata (substituting in
the real namespace and service account values), and wrote a corresponding
registration entry into the SPIRE Server. All of this happened automatically
within a few seconds of the `kubectl apply`.

This is the "identity as code" model: you commit YAML to git, the controller
reconciles it into the Server, and the Server starts issuing matching
SPIFFE IDs to matching pods. No human runs any ad-hoc command to grant an
identity. If you want to change who gets which identity, you edit the YAML
and apply it; everything reconciles.

**One detail worth looking at specifically**: notice the selector on each
entry:

```
Selector : k8s:pod-uid:ed9075f5-64f8-4c52-b736-5990b6a7dff9
```

That `pod-uid` is the unique ID of a specific running pod instance. The
selector binds this registration entry to that exact pod. A general label
or a class of pods would not give the same guarantee. If the pod is
deleted (say, during a rolling update), a new pod gets a new UID, and this
registration entry stops matching anything. The
Controller Manager notices the mismatch and reconciles a fresh entry pinned
to the new pod's UID within seconds. Per-instance identity, fully automated,
with no manual rotation or cleanup.

## Step 6: Prove the workload holds an identity *without* any secrets

This step is the payoff. Everything so far has been setup; this is where
the Bottom Turtle dissolves in front of you.

First, inspect the pod to confirm it really has no credentials of any kind:

```bash
POD=$(kubectl -n agents get pod -l app.kubernetes.io/name=mtls-client \
  -o jsonpath='{.items[0].metadata.name}')

kubectl -n agents describe pod "$POD" | grep -E "Environment|Mounts:"
```

You should see:
- `Environment: <none>`: literally zero environment variables. No API key,
  no bearer token, no cryptic `*_KEY` or `*_SECRET` variable you might see
  in a typical cloud-native application.
- Mounts: only two things are mounted into this pod:
  1. `/spiffe-workload-api`: a local socket, placed there by the SPIFFE
     CSI driver. This is how the pod talks to the SPIRE Agent.
  2. `/var/run/secrets/kubernetes.io/serviceaccount`: the standard
     Kubernetes service account token that Kubernetes injects into every
     pod. This is unused as a credential by our workload; Kubernetes just
     mounts it automatically.

Now look at what the pod itself reports about its identity. The client
binary logs its SVID on startup:

```bash
kubectl -n agents logs "$POD" | head -5
```

You will see output like:

```
client SVID: spiffe://oricastle.demo/ns/agents/sa/mtls-client
expected server: spiffe://oricastle.demo/ns/agents/sa/mtls-server
```

The pod has no credentials. It does not even hold a token for the Agent
socket. It opened a connection to a local Unix domain socket
(`/spiffe-workload-api/spire-agent.sock`, provided by the SPIFFE CSI
driver) and asked for an identity. That connection told the SPIRE Agent,
via the Linux kernel itself, which specific process was calling. The Agent
asked the Kubernetes kubelet which pod that process belonged to. The
kubelet answered with pod metadata: namespace, service account, labels,
and the pod UID. That metadata matched a registration entry the
Controller Manager had placed there, pinned to that exact pod UID. The
Server signed an SVID and sent it back.

No secret was ever created, stored, transmitted, or rotated. The workload
holds a cryptographic identity and can authenticate to anything in the
trust domain, having been handed nothing by a human and carrying nothing
sensitive in its environment.

The same is true of `mtls-server`:

```bash
kubectl -n agents logs -l app.kubernetes.io/name=mtls-server | head -3
```

Two pods with distinct verifiable identities, zero secrets between them.

## Step 7: Watch mutual authentication happen live (Milestone 2)

The two pods are not just holding identities, they are *using* them. The
client calls the server once every 15 seconds over mutual TLS. Each side
verifies the other's SPIFFE ID before the TLS handshake completes. If
verification fails, the connection is refused before any application
data flows.

Stream both log feeds in parallel to see it happen:

```bash
# Terminal 1: client
kubectl -n agents logs -f -l app.kubernetes.io/name=mtls-client

# Terminal 2: server
kubectl -n agents logs -f -l app.kubernetes.io/name=mtls-server
```

Client log (trimmed):

```
client SVID: spiffe://oricastle.demo/ns/agents/sa/mtls-client
expected server: spiffe://oricastle.demo/ns/agents/sa/mtls-server
response (200 OK): {"hello_from":"spiffe://oricastle.demo/ns/agents/sa/mtls-server","you_are":"spiffe://oricastle.demo/ns/agents/sa/mtls-client","at":"..."}
```

Server log (trimmed):

```
server SVID: spiffe://oricastle.demo/ns/agents/sa/mtls-server
listening on :8443
request from spiffe://oricastle.demo/ns/agents/sa/mtls-client
request from spiffe://oricastle.demo/ns/agents/sa/mtls-client
```

Two things are worth noticing.

1. On the server side, every incoming request is attributed to a specific,
   verified SPIFFE ID. The ID was not sent as a header or bearer token; it
   was read from the peer certificate presented during the TLS handshake.
   An attacker cannot forge this value without also forging a certificate
   the SPIRE trust bundle accepts, which would require compromising the
   SPIRE Server itself.

2. On the client side, the response includes `"you_are": "<client SPIFFE ID>"`
   echoed back by the server. This means the mutual TLS really was mutual:
   the server saw the client's identity. If the client had been running
   without a valid SVID, the server would have refused the connection
   before `/echo` was called.

No application-level authorization is enforced by the server in this demo
beyond "the caller is a member of the trust domain." Who is allowed to
call which endpoint with what scope is the subject of later work.

### The go-spiffe code behind all this

The Go source lives in [code/mtls/](../code/mtls/) and is about 100 lines
per binary. The essential pattern, from
[code/mtls/server/main.go](../code/mtls/server/main.go):

```go
source, err := workloadapi.NewX509Source(ctx,
    workloadapi.WithClientOptions(workloadapi.WithAddr(socketPath)))

tlsCfg := tlsconfig.MTLSServerConfig(
    source, source,
    tlsconfig.AuthorizeMemberOf(trustDomain),
)

srv := &http.Server{Addr: ":8443", TLSConfig: tlsCfg}
srv.ListenAndServeTLS("", "")
```

That is essentially the whole thing. The `workloadapi.NewX509Source`
constructor connects to the Agent socket and keeps the SVID and trust
bundle automatically refreshed. `tlsconfig.MTLSServerConfig` builds a
`*tls.Config` wired to that source and requires the client to present
a peer certificate that passes the specified authorization policy. The
rest is standard Go `net/http`.

## Step 8: Observe rotation

SVIDs are 4h by default in the hardened chart. If you want to see rotation
in the demo timeframe, override in `values-spire.yaml`:

```yaml
spire-server:
  # e.g. 2m for demo only. Production typically leaves this at 1h-4h to
  # avoid excessive server load from frequent re-signing.
  defaultX509SvidTTL: 2m
```

Then run `helm upgrade ...` to apply the change, and watch `SVID Valid Until`
advance every minute or two as the Agent renews the SVID silently in the
background. The workload itself does nothing; it just keeps working, with
a fresh cryptographic identity every couple of minutes. This is the
replacement for traditional certificate rotation processes.

## Recording the demo

- Use `asciinema` on each of steps 1-6 as separate casts, so each step
  can be re-recorded or embedded independently.
- Keep each cast under 90 seconds. If a step takes longer, the narration
  is probably too dense.
- The payoff shot is step 6: `Environment: <none>` followed by a successful
  SVID fetch.
- Be honest about the framing. This is a production-shaped local setup, and
  it is a demo. The two deltas from a production deployment are the replica
  count (one server rather than three) and the absence of an upstream CA
  chain. Both are capacity and integration knobs rather than architectural
  shortcuts. Say so in the narration.

## Tear-down

When you are done (or want to start fresh), remove the whole thing with a
single command:

```bash
kind delete cluster --name spire-demo
```

Everything goes: the cluster, all pods, persistent volumes, SPIRE state, the
Docker containers that were pretending to be Kubernetes nodes. Your host
machine returns to how it was before Step 1. The next `kind create cluster`
starts clean.

## Where to go next

- **[BREAK.md](BREAK.md)**: deliberate-failure exercises. The RUNBOOK shows
  the system working; BREAK.md shows it failing in specific, instructive
  ways. Understanding comes from predicting what will break and checking
  your predictions against reality.
- **[docs/CONCEPTS.md](../docs/CONCEPTS.md)**: if any of the concepts in
  this runbook felt hand-wavy, the CONCEPTS document unpacks them in depth
  with mermaid diagrams.
- **The project README**: for context on the wider project direction and
  why workload identity matters specifically for AI agents.
