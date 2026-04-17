# Concepts: SPIFFE, SPIRE, and why identity for AI agents is hard

This is the "how it actually works" companion to the blog posts. It builds up from zero and uses diagrams wherever a picture is clearer than a paragraph. Read it in order the first time; later, use it as a reference.

**Who this is for.** You do not need prior experience with security infrastructure, identity systems, or Kubernetes to follow along. A general familiarity with how software talks over the internet is enough. Jargon is defined on first use, and each section has a plain-English summary at the top so you can check your bearings before the details. Half an hour, start to finish, if you read patiently.

**Why you might care.** AI agents that act on your behalf (reading your documents, booking your flights, negotiating on your calendar) are about to become ordinary. The question "which agent is actually talking to which service, and is it allowed to?" has never been more important, and very few people outside a specialist corner of the industry understand how that question is answered. This document closes that gap.

Corrections welcome via GitHub issues.

## Contents

- [1. The problem: "turtles all the way down"](#1-the-problem-turtles-all-the-way-down)
- [2. SPIFFE: the vocabulary](#2-spiffe-the-vocabulary)
- [3. SPIRE: the runtime](#3-spire-the-runtime)
- [4. Two-phase attestation](#4-two-phase-attestation)
- [5. Putting it together: a multi-agent example](#5-putting-it-together-a-multi-agent-example)
- [6. Why this matters for AI agents specifically](#6-why-this-matters-for-ai-agents-specifically)

---

## 1. The problem: "turtles all the way down"

> **Plain English.** Software components constantly have to prove who they are to each other. Today they usually do this with passwords (called API keys, tokens, and so on). But to store those passwords safely, you need yet more passwords. To store those, you need another layer. Every layer of this chain is a place secrets can leak. It looks secure from the top. There is always a bottom, and that is where things go wrong.

Before we get to the answer, spend a minute on the problem. The hardest part of the whole subject has very little to do with cryptography. The hard part is the humbling realisation that most of how we authenticate software today is a trick we agreed to stop noticing.

Here is how software talking to software usually works. App A needs to call App B. App B expects a password to prove the caller is allowed. So App A sends the password with the call. Done.

But wait: where did App A get the password from? From a "secrets manager," a specialised database for storing passwords safely. And how did App A authenticate to the secrets manager? With *another* password. Where did that one come from? From a configuration file injected when the app started. Where did *that* come from? From the automated deployment pipeline. From a secret stored in GitHub. From a developer's laptop. Somewhere, at the bottom of the chain, a human typed a secret into a box.

```mermaid
graph LR
    A[App A] -->|password 1| B[App B]
    A -->|password 2| V[Secrets Manager]
    V -->|supplies password 1| A
    CI[Deployment Pipeline] -->|injects password 2| A
    GH[GitHub Secret] -->|supplies password 2| CI
    H[Human typing] -->|types password| GH

    style H fill:#f9d,stroke:#333,stroke-width:2px
```

This is the **bottom turtle** problem, named after an old joke: a scientist gives a lecture on cosmology, and an old lady in the audience says "rubbish, the world rests on the back of a giant turtle." "Madam, what does the turtle rest on?" "Another turtle." "And what does *that* turtle rest on?" "Young man, it's turtles all the way down."

Every traditional way software proves its identity has this same shape. There is always a bottom turtle: a secret, somewhere, that we just agreed not to look at too carefully. Every one of those secrets has the properties that make secrets dangerous. They can be copied. They can be stolen. They can be pasted into a chat by mistake. They can be logged accidentally. They can leak when a build system is compromised. And they live for weeks or months unless somebody remembers to change them.

**SPIFFE is the bet that you can build an identity system where there is no bottom turtle.** No secret sits at the root of the chain. Identity is derived from what a piece of software *is* and where it is *running*, and that is the only input required. The rest of this document is the mechanism that makes that claim work.

> A note on vocabulary: when people in this field say "workload," they just mean a piece of running software. A web service, an API, a background job, an AI agent, anything. If "workload" feels abstract, mentally substitute "program" or "service" and you will be fine.

---

## 2. SPIFFE: the vocabulary

> **Plain English.** SPIFFE is a specification, a rulebook for how workload identity should work. It defines five concepts: a **name** for a workload (SPIFFE ID), the **organisation boundary** the name belongs to (trust domain), the **digital ID card** that proves a workload holds that name (SVID), the **stamp** peers use to check the ID card is genuine (trust bundle), and the **doorway** workloads use to pick up their ID card (Workload API).

SPIFFE stands for **S**ecure **P**roduction **I**dentity **F**ramework **F**or **E**veryone. It is a specification: a document describing what identity for software should look like. Software that implements the specification comes next (that is SPIRE, in Section 3). What SPIFFE gives you is five words you need to know.

### SPIFFE ID

A unique name for a piece of software, shaped like a web address:

```
spiffe://<trust-domain>/<path>
```

Examples:

```
spiffe://acme.com/billing/payments
spiffe://oricastle.com/lexinox/case-analyst
spiffe://oricastle.com/outstanding-cv/agent-reviewer
```

A SPIFFE ID is a name, and it is public. Anyone can know it. Think of it like an email address: shareable, searchable, and by itself useless as proof of identity. What makes it mean something is the cryptographic proof that a particular workload actually holds that name. That proof is what the rest of SPIFFE is about.

If the `spiffe://` prefix looks unfamiliar, it is a "URI scheme" in the same family as `https://` or `mailto:`. It signals to anything reading it: this string is a SPIFFE identifier.

### Trust domain

The part before the path. It represents a **root of trust**: usually an organisation, environment, or security boundary. Think of it like the name of the authority that issues passports in a country. Workloads in the same trust domain share the same signing authority and can verify each other's identities automatically. Workloads in different trust domains can only trust each other through **federation**, an explicit agreement analogous to two countries recognising each other's passports.

Rule of thumb: put production and staging in different trust domains. Put different organisations in different trust domains. Do not put everything in one trust domain and hope it sorts itself out later.

### SVID: SPIFFE Verifiable Identity Document

The actual digital credential a workload presents when asked "who are you?" It contains exactly one SPIFFE ID and a cryptographic proof that the holder really is who the ID says. Two forms:

- **X.509-SVID**: an X.509 certificate (the same kind of certificate that proves a website is really the website you think it is when your browser shows a padlock icon) with the SPIFFE ID embedded in a field called the Subject Alternative Name (SAN). Used for encrypted and mutually-authenticated connections between services. This is the preferred form.
- **JWT-SVID**: a signed JSON Web Token (the `eyJhbGciOi...`-looking strings you may have seen if you have dabbled in web authentication). Used when you need to pass identity through intermediaries that cannot speak the certificate version. JWT-SVIDs can be copied and replayed if intercepted, so they are used sparingly.

SVIDs are **short-lived**. They are valid for minutes to hours, often measured in single digits. This is deliberate and it is the revocation mechanism: if something is compromised, you stop issuing new SVIDs, and existing ones expire automatically within the TTL window. Traditional certificate systems require a separate "Certificate Revocation List" (CRL) or online status check to declare a certificate invalid. SPIFFE replaces that machinery with short enough expiries that no revocation list is needed.

### Trust bundle

The set of root certificates a workload uses to verify that an SVID presented by another workload is authentic. Think of it like the sample signature your bank keeps on file so it can check later signatures against it. This is public information, safe to share, and the Workload API (next) distributes it.

### Workload API

A local communication channel on each machine (technically a Unix domain socket on Linux/macOS, a named pipe on Windows) that the SPIRE Agent exposes. A workload asks this channel for two things:

- its own current SVID (its digital ID card)
- the current trust bundle (the stamp it uses to verify other workloads' ID cards)

**The critical detail**: no credentials of any kind are needed to call the Workload API. The workload just connects. The act of *being the specific process on the specific machine that connected* is the authentication. This probably sounds like magic or cheating. Section 4 unpacks exactly how that works.

---

## 3. SPIRE: the runtime

> **Plain English.** SPIRE is the software implementation of the SPIFFE specification. It has two parts: a central brain (the Server) that decides which workloads are allowed which identity, and helpers on every machine (Agents) that hand out the actual ID cards to the right software on that machine.

[SPIRE](https://github.com/spiffe/spire) is the production-ready software that implements SPIFFE. Think of it as the difference between the *rules* of the postal system and the actual post offices that deliver letters. If you deploy workload identity in your organisation today, you almost certainly deploy SPIRE or a commercial product built on top of it.

SPIRE has two components.

```mermaid
graph TB
    subgraph Server["SPIRE Server (central)"]
        RE[Registration Entries<br/>Policy: 'workload with these<br/>properties gets this SPIFFE ID']
        CA[Signing CA<br/>Trust Domain Root]
    end

    subgraph NodeA["Node A"]
        AgentA[SPIRE Agent A]
        WL1[Workload 1]
        WL2[Workload 2]
        AgentA -.workload attestation.-> WL1
        AgentA -.workload attestation.-> WL2
    end

    subgraph NodeB["Node B"]
        AgentB[SPIRE Agent B]
        WL3[Workload 3]
        AgentB -.workload attestation.-> WL3
    end

    Server -->|node attestation<br/>+ signed SVIDs| AgentA
    Server -->|node attestation<br/>+ signed SVIDs| AgentB
```

**The SPIRE Server** is the central authority for a trust domain. You typically deploy one per organisation or per environment. It does three things:

1. Stores **registration entries**: a policy database that says, for each identity in the trust domain, "a workload with these specific properties gets this SPIFFE ID." Think of it like a guest list at the door of a venue: "anyone in a red jacket with a named lanyard goes to Table 5."
2. Authenticates every SPIRE Agent that wants to operate on its behalf (this process is called **node attestation** and we cover it in Section 4).
3. Signs SVIDs: the actual cryptographic act of producing the ID cards. (The signing key itself is held in a plug-in module called a `KeyManager`, which can store the key on disk, in a cloud key-management service like AWS KMS, or in tamper-resistant hardware. The Server uses the key; it does not necessarily hold the raw key in memory.)

**The SPIRE Agent** runs on every machine where identified workloads live. On a traditional server it runs as a background service (a "daemon"). On a Kubernetes cluster it runs as one pod per machine (a "DaemonSet"). On bare-metal Linux it runs as a "systemd unit." The specifics vary by platform; the role does not. Each Agent has three jobs:

1. Authenticate itself to the Server when it starts up, using **platform evidence** (explained in Section 4).
2. Expose the Workload API (the local doorway from Section 2) for workloads on its machine to call.
3. When a workload calls that doorway, inspect the caller and decide which SPIFFE ID, if any, it is entitled to (this process is called **workload attestation**), then hand back the corresponding SVID.

Neither the Server nor the Agent holds any long-lived secret that a human handed to them. Their own identities come from the **attestation mechanism**, which is the next section and the heart of the whole thing.

---

## 4. Two-phase attestation

> **Plain English.** This is the heart of SPIFFE. Instead of a workload proving who it is with a password, the environment around the workload (the cloud provider, the operating system, the orchestration platform) vouches for it. The process has two stages. First the machine proves it is a real, expected machine. Then, once trust is established at the machine level, the software running on that machine is identified by the attributes it carries (its container image, service account, labels, and so on) rather than by any secret it holds.

This is the part that makes SPIFFE work without a bottom turtle. "Attestation" is a somewhat formal word that essentially means "evidence that a third party provides about something." The process happens in two stages.

### Phase 1: node attestation (proving the machine is real)

When a SPIRE Agent starts up, it needs to prove to the Server that it is running on a legitimate machine (a "node"). It does this with **platform evidence**: a proof the machine can obtain from its surrounding environment, based purely on where it is running.

Node attestation happens at least once, at startup. For some attestation methods (like `join_token`, a one-time code) the token is single-use; the Agent's own SVID is then refreshed continuously on a separate path. For others (like `k8s_psat`, which uses Kubernetes-issued tokens) the evidence is naturally re-fetchable and the Agent can be configured to re-attest periodically. The important property is that the Agent never accumulates a long-lived secret of its own.

Different platforms offer different kinds of evidence:

| Platform | Evidence used | How it is verified |
|---|---|---|
| AWS | An "Instance Identity Document" that AWS automatically issues to every virtual machine it runs, signed by AWS | Server checks the signature against AWS's public keys |
| Google Cloud | A similar "Instance Identity Token" issued by Google | Server checks the signature against Google's public keys |
| Kubernetes | A "Projected Service Account Token": a short-lived token the Kubernetes API issues to every pod | Server calls Kubernetes's own `TokenReview` endpoint, which asks "is this token still valid?" |
| TPM-equipped hardware | A signature from the TPM (Trusted Platform Module, a tamper-resistant chip built into many modern computers) | Server verifies against the TPM's pre-registered key |
| Bare-metal machines | A pre-installed X.509 certificate (the "x509pop" method) | Server verifies against a known Certificate Authority |

Notice what is *not* on this list: "a password." None of these are shared secrets. Every one of them is either a platform-signed document (which the platform has to issue and an attacker cannot forge) or a hardware-rooted proof (where a physical chip does the signing).

```mermaid
sequenceDiagram
    participant N as Node (OS/Platform)
    participant A as SPIRE Agent
    participant S as SPIRE Server

    Note over A: Agent process starts
    A->>N: "Give me my platform evidence"
    N-->>A: IID / PSAT / TPM attestation
    A->>S: "Here is my evidence. Attest me."
    S->>S: Verify evidence with platform<br/>(e.g. call K8s TokenReview)
    S-->>A: "Verified. Here is your SVID<br/>spiffe://example.org/spire/agent/<ID>"
    Note over A: Agent now has its own<br/>cryptographic identity
```

Once Phase 1 is done, the Agent itself has a SPIFFE ID and a short-lived SVID. It is now a trusted participant in the trust domain, able to attest workloads on its node.

### Phase 2: workload attestation (proving the software is the expected software)

This happens every time a workload calls the Workload API to ask for its SVID.

The workload itself does nothing special. It opens a local connection (the Unix domain socket we met in Section 2) and asks for its SVID. No token, no API key, no bearer credential of any kind. The Agent does all of the actual identification work:

1. It asks the **operating system** which process connected. This uses a kernel feature (called `SO_PEERCRED` on Linux) where, when two local processes talk over a Unix domain socket, the kernel itself reveals to the receiving side exactly which process is on the other end, including its process ID (PID). This matters because the calling process cannot lie about its PID. The kernel is reporting it, and the kernel sits outside the calling process's reach.
2. With the PID in hand, the Agent uses **workload attestors**: plug-in modules that can look up facts about a process from the platform it is running on.
   - The `unix` attestor asks the Linux kernel via `/proc` for the user ID, group ID, and executable path of the process.
   - The `docker` attestor asks the Docker daemon what container that process belongs to, what image it was started from, and what labels it was given.
   - The `k8s` attestor asks the Kubernetes kubelet (the per-node Kubernetes agent) what pod that process belongs to, in which namespace, with which service account and labels.
3. The facts returned are called **selectors**. The Agent matches these against the registration entries the Server holds. A registration entry reads like a rule:

   > "For any pod in namespace `agents` with service account `workload-a` and label `app=case-analyst`, issue the SPIFFE ID `spiffe://oricastle.com/lexinox/case-analyst`."

4. If exactly one registration entry matches the facts, the Agent issues the corresponding SVID. If none match, the workload is refused. If more than one matches, the Agent follows specific resolution rules (usually: the first one that fully matches wins).

```mermaid
sequenceDiagram
    participant W as Workload Process
    participant K as Kernel
    participant A as SPIRE Agent
    participant P as Platform APIs<br/>(kubelet, Docker, /proc)
    participant S as SPIRE Server

    Note over W: Workload starts (no secrets)
    W->>A: connect() to Workload API socket
    K-->>A: peer PID = 42 (via SO_PEERCRED)
    A->>P: "Who is PID 42?"
    P-->>A: namespace=agents, sa=workload-a,<br/>labels=[...], image=X
    A->>A: Match selectors against<br/>registration entries
    alt match found
        A->>S: "Workload attested. Sign SVID."
        S-->>A: signed X.509-SVID
        A-->>W: SVID + trust bundle
    else no match
        A-->>W: "No identity issued" (permission denied)
    end
```

Notice where the workload's identity came from. It came from what the kernel, the kubelet, and the container runtime said about the workload. The workload itself did not present a secret, and could not have. The entire attestation was done *about* the workload by components around it.

This is the reason we say "no bottom turtle." There is no secret at the root of the chain. The chain bottoms out in platform evidence: cryptographic proofs issued by the cloud provider, the Kubernetes API server, or the hardware itself. These proofs are signed by authorities the workload cannot impersonate, and the workload is never given a key it could leak.

If the mechanism still feels abstract, the fastest way to make it concrete is to read the sequence diagram above, then run [the demo](../demo/RUNBOOK.md). Seeing a running workload fetch a valid SVID while having zero credentials in its environment makes the mechanism click in a way prose cannot.

---

## 5. Putting it together: a multi-agent example

> **Plain English.** Let's tie it all together with a realistic example. Picture two AI agents working together, each with its own name tag issued by the system. When they talk to each other, they check each other's name tags automatically. No human ever typed a password into either of them. If one gets hacked, you take its name tag away, and within minutes it cannot do anything.

Let's walk through a concrete scenario.

Imagine you are deploying a legal-AI system on Kubernetes (a popular platform for running containerised software). You have two AI agents in this system: a **case analyst** that reads legal documents and summarises them, and a **document retriever** that fetches documents from a store. Each runs as a separate "Deployment" (the Kubernetes term for a piece of software that is running with N copies).

With SPIRE, the setup looks like this:

```mermaid
graph TB
    subgraph K8s["Kubernetes cluster (trust domain: oricastle.com)"]
        subgraph Server["SPIRE Server"]
            Entry1["Entry:<br/>ns=lexinox-prod<br/>sa=case-analyst<br/>→ spiffe://oricastle.com/lexinox/case-analyst"]
            Entry2["Entry:<br/>ns=lexinox-prod<br/>sa=doc-retriever<br/>→ spiffe://oricastle.com/lexinox/doc-retriever"]
        end

        subgraph Node["Worker Node"]
            Agent[SPIRE Agent<br/>DaemonSet]
            CA[Case Analyst pod<br/>sa=case-analyst]
            DR[Doc Retriever pod<br/>sa=doc-retriever]
        end

        Server <-.-> Agent
        Agent -.SVID.-> CA
        Agent -.SVID.-> DR
        CA <-->|mTLS, each<br/>verifies the<br/>other's SVID| DR
    end

    Corpus[(Document Corpus)]
    DR <-->|mTLS, corpus verifies<br/>DR's SVID| Corpus
```

**What you write as the operator** (a short configuration file, committed to a git repository like any other code):

```yaml
apiVersion: spire.spiffe.io/v1alpha1
kind: ClusterSPIFFEID
metadata:
  name: case-analyst
spec:
  spiffeIDTemplate: 'spiffe://oricastle.com/lexinox/{{ .PodSpec.ServiceAccountName }}'
  podSelector:
    matchLabels:
      app: case-analyst
      tier: lexinox
```

If you have not seen YAML before: it is a plain-text configuration format, a little like a JSON file but easier on the eyes. The file above declares, in essence: "any pod that matches the labels `app: case-analyst` and `tier: lexinox` should be given a SPIFFE ID of the form `spiffe://oricastle.com/lexinox/<whatever the pod's service account name is>`." This one file is the entire identity policy for this agent. You put it in git; the SPIRE Controller Manager watches for changes and syncs them into the SPIRE Server automatically.

**What happens at runtime** when the case analyst pod actually starts running:

1. The pod starts. It has no Secrets mounted, no API keys in env vars, no credentials of any kind. The only unusual thing is that `/spiffe-workload-api/spire-agent.sock` is present, projected into the pod by the SPIFFE CSI driver.
2. The case-analyst process connects to that socket and asks for its SVID.
3. The Agent on that node asks the kubelet: "which pod owns this PID?" The kubelet answers: "pod `case-analyst-7d9f` in namespace `lexinox-prod`, service account `case-analyst`, labels `app=case-analyst, tier=lexinox`."
4. The Agent matches those selectors against the registration entry (auto-created by the SPIRE Controller Manager from the `ClusterSPIFFEID` CRD).
5. The Agent hands back an X.509-SVID with `spiffe://oricastle.com/lexinox/case-analyst` embedded in the SAN URI.

**When case-analyst needs to call doc-retriever**:

1. Case-analyst opens a TLS connection to doc-retriever. Its TLS client presents its own SVID as the client certificate.
2. Doc-retriever's TLS server presents *its* SVID as the server certificate.
3. Each side validates the other's SVID against the trust bundle (both are in the same trust domain, so the bundle matches).
4. Each side reads the SPIFFE ID out of the peer's SAN field, and applies application-level policy (for example, "only case-analyst may call `/documents/fetch`").
5. Session established. No password was involved anywhere in the chain.

**When the SVID is about to expire** (SVIDs are short-lived, expiring in minutes to hours depending on configuration), the Agent silently renews it behind the scenes. The workload does not have to do anything. Language-specific SPIFFE libraries like `go-spiffe` (for Go) or `java-spiffe` (for Java) handle the rotation transparently, swapping the freshly-issued certificate in without the workload noticing.

**If the case-analyst pod is compromised** (say, an attacker has managed to exploit a bug and is running code inside it):

1. You delete the `ClusterSPIFFEID` configuration or the Deployment.
2. The Controller Manager sees the change and removes the corresponding registration entry from the Server.
3. The next time that pod's Agent tries to renew the SVID, the Server refuses. No new SVID is issued.
4. The existing SVID expires in minutes.
5. That is the entire revocation mechanism. No CRL (Certificate Revocation List), no OCSP (Online Certificate Status Protocol), no scramble to rotate a shared secret that might be in a dozen places.

Compare this with a traditional API-key model: once a key leaks, you have to find every copy of that key in every config file, secrets manager, and environment variable across the whole system, change them all, and hope you did not miss one. SPIFFE replaces that whole category of incident response with "short expiry plus stop renewing."

---

## 6. Why this matters for AI agents specifically

> **Plain English.** Everything above was designed before AI agents became mainstream. The explosion of autonomous agents (software that spins up, acts on your behalf, and disappears within seconds) has made the identity problem dramatically more urgent. Traditional security tools like API keys and login tokens were designed for humans or for stable long-running servers. They do not cope well with software that acts on behalf of a specific person for exactly one request, then vanishes. SPIFFE handles that case directly.

Everything above was true before AI agents existed. The SPIFFE specification was written in 2018. Running SPIRE to secure communication between Kubernetes services has been a mature pattern for years. So why does this matter *now*?

Because the number of components in your software that need to prove who they are has just gone up by an order of magnitude, and the *shape* of those components has changed.

A traditional software architecture has tens, maybe hundreds, of named services. Each one runs continuously, is deployed by a human-approved release process, and has a relatively stable identity for months or years. That is a manageable universe for old-style identity tooling.

An AI-agent architecture looks different. A modern LLM-driven agent might:

- spawn a sub-agent to handle a delegated sub-task, use it for four seconds, then discard it
- decide at runtime to call a tool that nobody pre-authorised, based on something the LLM inferred from user input
- act *on behalf of* a specific human user, with that user's specific permissions, for exactly one request, and then forget about them
- talk to another agent that was itself spawned by a different user thirty seconds ago

None of the traditional identity machinery handles this gracefully. API keys are long-lived and coarse-grained ("this key can do everything"). OAuth and similar login flows assume a human with a browser. Pre-shared secrets assume stable, known consumers. All of these models strain the moment identity becomes ephemeral (lives seconds), machine-to-machine (no human in the loop), and scoped per request (a different permission set each time).

SPIFFE's model of short-lived identities derived from attested properties of the running software, with no shared secrets anywhere in the chain, is a much better fit for agents than anything that preceded it.

But identity alone is only half of the problem. SPIFFE tells you **who** the agent is. It does not tell you:

- *What* data the agent is allowed to see
- *Which* tools the agent is allowed to call
- *How much* context the agent can retrieve for this specific request
- *Whether* the agent is allowed to act on this specific user's behalf, for this specific task

That second half of the problem is called **authorization** (often shortened to "authz," as distinct from **authn** for authentication, which asks "who are you"). Authorization for AI agents is an open problem that nobody has the right answer to yet, and it is the direction this project is heading in the longer term. SPIFFE is the foundation. The layer on top, sometimes called *context governance*, is being invented in the open right now.

To see all of this moving live, try [demo/RUNBOOK.md](../demo/RUNBOOK.md) (the working demo of the identity foundation) and [demo/BREAK.md](../demo/BREAK.md) (exercises that make the mechanism concrete by breaking it on purpose).
