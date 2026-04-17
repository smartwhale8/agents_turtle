# agents_turtle

> Verifiable workload identity for AI agent systems. Production-shaped, fully local, open source.

A working implementation of [SPIFFE](https://spiffe.io) / [SPIRE](https://github.com/spiffe/spire), the CNCF graduated standard for cryptographic workload identity, deployed on Kubernetes with the official [SPIFFE hardened Helm chart](https://github.com/spiffe/helm-charts-hardened). The demo runs entirely on your laptop in Docker via [kind](https://kind.sigs.k8s.io), with no cloud accounts, no paid services, and no pre-shared secrets anywhere in the stack.

The name references _The Bottom Turtle_, the free O'Reilly book on SPIFFE/SPIRE. The "turtles all the way down" problem, where a system needs a secret to get a secret to get a secret, is the failure mode workload identity was designed to eliminate. It is also the practical gap between today's AI agent deployments and the security posture enterprise adopters expect.

## Why this matters

The number of components in modern software that must authenticate to each other has grown by an order of magnitude in the last two years. Services, functions, containers, and autonomous AI agents that spin up, call tools, talk to other agents, and disappear within seconds. The traditional authentication toolkit (API keys, bearer tokens, long-lived OAuth grants) was designed for humans and stable services. For agent systems it strains across multiple axes: scope granularity, lifecycle, attribution, and credential sprawl.

SPIFFE is the mature answer. The specification dates to 2018, the reference implementation is production-deployed at scale, and the project reached CNCF graduation in 2022. Outside a narrow circle of infrastructure engineers, few of the teams currently building AI agent systems have engaged with what SPIFFE provides or why it applies directly. This project closes that gap with working code and accessible writeups.

## What's inside

### `docs/CONCEPTS.md`: SPIFFE/SPIRE reference

Walkthrough of SPIFFE IDs, SVIDs, trust domains, the Workload API, and two-phase attestation, with mermaid diagrams throughout. Starts from zero; reads in about 30 minutes.

### `demo/`: SPIRE on Kubernetes, production-shaped, local

- `cluster/kind-config.yaml`: 3-node kind cluster with the API server flags required for PSAT attestation
- `helm/values-spire.yaml`: overrides for the `spiffe/spire` chart (trust domain, cluster name, replica count)
- `workloads/`: sample workloads (`mtls-client`, `mtls-server`) plus `ClusterSPIFFEID` CRDs (declarative identity policy)
- `RUNBOOK.md`: narrated walkthrough of the full flow
- `BREAK.md`: deliberate-failure exercises

Architecture: `k8s_psat` node attestation, SPIRE Controller Manager reconciling `ClusterSPIFFEID` CRDs into registration entries, SPIFFE CSI driver projecting the Workload API socket into pods. This is the pattern deployed by enterprises running SPIRE in production. The deltas from a production deployment are HA replica count (single server) and the absence of an upstream CA chain. Both are configuration choices rather than architectural shortcuts.

### `code/mtls/`: Go client and server demonstrating SPIFFE mTLS

Two small Go binaries built on `github.com/spiffe/go-spiffe/v2`:

- `code/mtls/server/`: HTTPS server that fetches its SVID from the Workload API, requires incoming peers to present a valid SVID from the same trust domain, and echoes the caller's verified SPIFFE ID back in the response.
- `code/mtls/client/`: HTTPS client that fetches its SVID and calls the server on a loop, refusing to connect unless the server presents a specific expected SPIFFE ID.

Built into distroless non-root container images via multi-stage Docker builds. `scripts/build-and-load.sh` compiles both and loads them into the running kind cluster.

## Quickstart

> Versions pinned below are the ones that worked for me in April 2026. Check `helm search repo spiffe/` for current releases. The SPIRE hardened chart is developed against Helm 3; Helm 4 works in my testing but is newer.

```bash
# Prereqs: Docker, kubectl, kind, helm

# 1. Create the cluster
kind create cluster --config demo/cluster/kind-config.yaml

# 2. Install SPIRE via the official hardened chart
helm repo add spiffe https://spiffe.github.io/helm-charts-hardened/
helm repo update

helm upgrade --install --create-namespace --namespace spire-mgmt \
  spire-crds spiffe/spire-crds --version 0.5.0

helm upgrade --install --create-namespace --namespace spire-server \
  spire spiffe/spire --version 0.28.4 \
  --values demo/helm/values-spire.yaml

# 3. Build the mTLS demo workloads and load them into the cluster
./scripts/build-and-load.sh

# 4. Deploy the workloads
kubectl apply -f demo/workloads/namespace.yaml
kubectl apply -f demo/workloads/clusterspiffeids.yaml
kubectl apply -f demo/workloads/mtls-server.yaml
kubectl apply -f demo/workloads/mtls-client.yaml
```

Once the pods are `Running`, watch the mTLS traffic:

```bash
kubectl -n agents logs -f -l app.kubernetes.io/name=mtls-server
# In another terminal:
kubectl -n agents logs -f -l app.kubernetes.io/name=mtls-client
```

The server logs will show each incoming request attributed to a verified SPIFFE ID (`request from spiffe://oricastle.demo/ns/agents/sa/mtls-client`), and the client logs will show successful `200 OK` responses including the server's SPIFFE ID. Neither pod has any credentials configured. See [demo/RUNBOOK.md](demo/RUNBOOK.md) for the full narrated flow.

## Roadmap

- [x] **Identity without secrets.** Production-shaped SPIRE on Kubernetes with CRD-driven identity policy. Sample workloads receive distinct SPIFFE IDs via platform attestation, with no credentials provisioned into them.
- [x] **Workload-to-workload authentication.** A `go-spiffe` mTLS client/server pair (see [code/mtls/](code/mtls/)) demonstrating end-to-end authenticated communication between two pods. Each side verifies the other's SPIFFE ID before the TLS handshake completes; the server extracts the caller's SPIFFE ID from the peer certificate and logs it on every request. Zero shared secrets anywhere.
- [ ] **MCP server as a first-class identified workload.** A [Model Context Protocol](https://modelcontextprotocol.io) server deployed with its own `ClusterSPIFFEID`. Demonstrates the operational shift when every tool invocation carries a verified workload identity.

Subsequent work extends toward authorization, scoped context access, and on-behalf-of flows: the layer on top of identity that determines what a verified agent is allowed to do. This is where the open problems for AI agent systems live, and where the project is heading.

Published writeups at [smartwhale8.github.io/writing](https://smartwhale8.github.io/writing).

## Standing on shoulders

This project would not exist without:

- The [SPIFFE](https://spiffe.io) and [SPIRE](https://github.com/spiffe/spire) communities, who built this foundation and maintain the excellent hardened Helm charts this demo is built on.
- The free O'Reilly book [_Solving the Bottom Turtle_](https://spiffe.io/book/), a rare kind of resource.
- The body of CyberArk / Venafi / Jetstack work on [Secure Workload Access](https://www.cyberark.com/solutions/secure-workload-access/), and the [_Workload Identity Day Zero_](https://blog.gitguardian.com/workload-identity-day-zero-atlanta/) community events at KubeCon.

The framing "identity is necessary but not sufficient", with SPIFFE providing identity and *what context a verified agent can retrieve* being a separate and harder problem, is also the thesis behind [BoltMCP](https://www.boltmcp.io), a startup tackling the context-governance layer on top of workload identity.

## About

Maintained by [Prashant Yadava](https://smartwhale8.github.io), founder of OriCastle. OriCastle builds multi-agent AI systems for production: legal AI at Lexinox, adversarial multi-agent job applications at [Outstanding.CV](https://outstanding.cv). This project sits at the intersection of those systems and the workload identity infrastructure being deployed to secure them.

Issues and corrections via GitHub. See [CONTRIBUTING.md](CONTRIBUTING.md) for the scope of contributions currently accepted.

## License

[Apache-2.0](LICENSE).
