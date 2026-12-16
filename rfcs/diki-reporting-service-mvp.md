# Diki-reporting-service

```mermaid
flowchart LR
  subgraph seeds["Seeds"]
    gardenlet["gardenlet"]
    cp@{ shape: procs, label: "shoot control planes" }
  end

  subgraph rg["runtime-garden"]
    api["garden-api"]
    disc["gardener-discovery-server"]
    drs["diki-reporting-service"]
  end

  s3[("S3 object store")]
  user(["User"])

  gardenlet -. "request WI token" .-> api
  cp -- "PUT report (WI JWT)" --> drs
  drs -- "store / read" ---> s3
  drs -. "TokenReview · SAR" .-> api
  drs -. "JWKS" .-> disc
  %% Invisible link keeps the user to the right of the service.
  disc ~~~ user
  user -- "retrieve report JSON" --> drs

  classDef box fill:#ffffff,stroke:#8c959f,color:#24292f
  classDef main fill:#ddf4ff,stroke:#0969da,stroke-width:2px,color:#0a3069,font-weight:bold
  classDef ext fill:#fff8c5,stroke:#9a6700,color:#3b2300
  class gardenlet,cp,api,disc box
  class drs main
  class s3,user ext
  style seeds fill:#f6f8fa,stroke:#d0d7de,color:#24292f
  style rg fill:#f6f8fa,stroke:#d0d7de,color:#24292f

  %% linkStyle indices follow the order of the links above, invisible links included.
  linkStyle 1 stroke:#0969da,stroke-width:2px
  linkStyle 2 stroke:#9a6700,stroke-width:2px
  linkStyle 6 stroke:#1a7f37,stroke-width:2px
  linkStyle 0,3,4 stroke:#8c959f
```

Implement `diki-reporting-service`, an HTTP service that allows [diki](https://github.com/gardener/diki) scan jobs to push compliance-scan reports to S3-compatible object storage, and provides operators and dashboards a way to retrieve those reports as JSON, with access gated by the caller's existing Gardener RBAC permissions.

- **Ingest** is authenticated by a Gardener `WorkloadIdentity` (WI) JWT over server TLS. The shoot and project identity is derived from the token claims, not from the URL.
- **Retrieve** is authenticated by a garden user token and authorized via `SubjectAccessReview` against a virtual resource `dikireports.authorization.extensions.gardener.cloud`.

The service runs in the runtime garden cluster and can be deployed as part of the garden-class runtime charts.

Two listeners:

| Port | Endpoint | Transport / auth |
|------|----------|------------------|
| `:8443` | API: `PUT /v1/reports/{complianceScanUID}` (ingest), `GET .../reports` (retrieve) | **TLS** + WI JWT (ingest) / garden user token + SAR (retrieve) |
| `:8080` | `GET /healthz` `/readyz` `/metrics` | plain HTTP, cluster-internal, unauthenticated |

Ingest and retrieve share one TLS listener. They differ only in how the bearer token is verified, and the two token types cannot be confused: a WI JWT fails `TokenReview` (the virtual garden does not accept the WI issuer), and a user token fails JWKS verification and the `aud` check.

**Example configuration:**
```yaml
apiVersion: config.service.diki.gardener.cloud/v1alpha1
kind: ReportingServiceConfiguration
server:
  api:                     # ingest (PUT) + retrieve (GET), server-side TLS
    bindAddress: ":8443"
    tls:
      certFile: /etc/diki/tls.crt
      keyFile: /etc/diki/tls.key
  health:                  # /healthz, /readyz, /metrics; cluster-internal, plain HTTP
    bindAddress: ":8080"
ingest:
  # Maximum report size, see "Size limits" under ingest.
  maxReportSize: 64Mi
auth:
  workloadIdentity:        # ingest; mandatory
    # Gardener WorkloadIdentity issuer URL — the exact "iss" claim of the tokens.
    issuer: https://discovery.ingress.garden.example.com/garden/workload-identity/issuer
    # Acceptable "aud" values. The WorkloadIdentity resource must list one in spec.audiences.
    audiences:
      - diki-reporting-service
    # WorkloadIdentity whose JWTs are accepted (namespace is always `garden`).
    # Security-critical.
    allowedIdentities:
      - namespace: garden
        name: diki-reporting-service
        uid: <workload-identity-uid>
  garden:                  # retrieve; TokenReview + SubjectAccessReview
    kubeconfigPath: /etc/diki/garden-kubeconfig
objectStore:
  s3:
    bucket: diki-reports
    region: eu-west-1
    # Custom S3-compatible endpoint (Ceph RGW, MinIO). When set, path-style addressing
    # is enabled and SDK checksum trailers are disabled. Leave empty for AWS S3.
    endpoint: https://s3.example.com
    # STS endpoint of the S3-compatible object store (Ceph RGW, MinIO). Required when `endpoint`
    # is set and the ServiceAccount token is used. Leave empty for AWS (regional STS).
    stsEndpoint: https://sts.example.com
    # AWS shared config file (INI). Contains either static keys or a web identity
    # (ServiceAccount token). See "Object store authentication".
    credentialsFile: /etc/diki/s3-credentials
```

---

## Identity: WorkloadIdentity

Ingest identity comes from a Gardener WI JWT minted by the shoot's gardenlet. With gardener/gardener#16284, a `shoot` claim is present only if a gardenlet minted the token for a shoot on its own seed, for a WI the seed references. That makes the claims a reliable source of identity, so the shoot/project are taken from the token, never from the URL.

### Garden-side prerequisites

1. **Create the `WorkloadIdentity`** in the `garden` namespace (required — `seedReferencesWorkloadIdentity` hard-codes the `garden` namespace):
   ```yaml
   apiVersion: security.gardener.cloud/v1alpha1
   kind: WorkloadIdentity
   metadata:
     name: diki-reporting-service
     namespace: garden
   spec:
     audiences:
       - diki-reporting-service
     targetSystem:
       type: diki-reporting-service
   ```
   Deployed manually in the `garden` namespace of the virtual garden for the MVP.

2. **Reference it from every seed** that may host diki-enabled shoots, via `Seed.spec.resources` (ManagedSeed / `Gardenlet` seed config, or the Seed manifest):
   ```yaml
   spec:
     resources:
     - name: diki-reporting-service
       resourceRef:
         apiVersion: security.gardener.cloud/v1alpha1
         kind: WorkloadIdentity
         name: diki-reporting-service   # resolved in the `garden` namespace
   ```
   This authorizes the seed's gardenlet to mint tokens for the WI through the SeedAuthorizer graph — **no extra RBAC is needed**. It is expected to be present on the seed. If a seed is missing the reference, token minting returns `403` and the export for shoots on that seed simply fails.

3. **No manual Secrets.** The extension creates the token-requestor Secret in each shoot's control-plane namespace with the Shoot as context object. gardenlet mints and renews the token; the extension mounts it into diki-operator, which passes it to the exporter for the reporting service output only (see [Exporter](#exporter-diki-operator)).

### Token-requestor Secret (created by the extension)

The shoot-class extension creates this in the shoot's **control-plane namespace** (`shoot--<project>--<shoot>`) on `Reconcile`/`Restore` and deletes it on `Delete`. On `Migrate` the destination seed re-creates it. gardenlet requires the Secret to live in the shoot's control-plane namespace with a matching UID; any other namespace is rejected.

Use Gardener's helper (`pkg/utils/workloadidentity`, `NewSecret(...).For(name, "garden", providerType).WithContextObject(...)` / `Deploy(...)`) so labels (including `workloadidentity.security.gardener.cloud/provider`), the `token` key, and optimistic locking against gardenlet's token writes are handled correctly. The extension needs the WI name as configuration.

### <a name="exporter-diki-operator"></a>Exporter (diki-operator)

The reporting service is configured as an operator **default output** (`controllers.complianceScan.defaultOutputs`), a webhook like any other. diki-operator `main` already supports everything this needs; no diki-operator API change is required:

- default outputs use the report-exporter's own webhook config, including `bearerTokenFile` (gardener/diki-operator#168, #169);
- webhook URLs can contain `{{ .ComplianceScanMeta.UID }}`, which the exporter replaces with the scan UID before sending (gardener/diki-operator#171).

```yaml
# diki-operator configuration, rendered by the shoot-class extension
controllers:
  complianceScan:
    defaultOutputs:
    - name: diki-reporting-service
      type: Webhook
      config:
        url: https://diki-reports.ingress.garden.example.com/v1/reports/{{ .ComplianceScanMeta.UID }}
        method: PUT
        # Path in the diki-operator Pod. The extension mounts the token-requestor Secret here.
        bearerTokenFile: /var/run/secrets/diki/reporting-service/token
```

How the token gets to the request:

1. The extension mounts the token-requestor Secret (`token` key) into the diki-operator Pod. Both live in the shoot's control-plane namespace on the seed.
2. On each reconcile of a `ComplianceScan`, diki-operator reads `bearerTokenFile` and copies the token into the scan's outputs-credentials Secret (`outputs-creds-<scan UID>`, in the DikiRunner namespace on the seed). That Secret is mounted into the exporter and owned by the diki-run Job, so it is deleted with the Job.
3. The exporter sends `Authorization: Bearer <token>` on this output's request only. No other output gets the header.

- **Only default outputs can use the token.** `bearerTokenFile` is a path in the operator's own filesystem and exists only in the operator configuration. User-defined `ReportOutput`s reference credentials via `credentialsRef`, which is resolved in the shoot cluster, so they cannot reach the seed-side token.
- **The token is copied, once per scan.** The copy is short-lived (deleted with the Job), stays in the same seed namespace as the original, and is a snapshot taken when the scan is reconciled. gardenlet renews the token well before it expires, so the copy is valid for much longer than a scan takes. A renewed token is picked up by the next scan, after kubelet has updated the mounted file.
- **Retries.** The exporter does not retry today. Retrying on network errors, `429` and `5xx` is the one diki-operator change still proposed. `PUT` is idempotent (see [ingest](#ingest)), so retries are safe.

**Opt-out.** The reporting service is a regular default output, so `ComplianceScan.spec.disableDefaultOutputs: true` skips it, like every other default output. Shoot owners decide per scan whether its report is sent. This is existing diki-operator behaviour; nothing changes there.

---

## Object store authentication

`objectStore.s3.credentialsFile` is an [AWS shared config file](https://docs.aws.amazon.com/sdkref/latest/guide/file-format.html). The `default` profile must contain **exactly one** of two credential types.

**Static keys:**
```ini
[default]
aws_access_key_id     = AKIA...
aws_secret_access_key = ...
```

**ServiceAccount token (web identity):** the token is exchanged for short-lived credentials via `sts:AssumeRoleWithWebIdentity`, the same mechanism as EKS IRSA and Gardener's AWS workload identity.
```ini
[default]
role_arn                = arn:aws:iam::123456789012:role/diki-reporting-service
web_identity_token_file = /var/run/secrets/diki/s3/token
```

The service uses the fixed session name `diki-reporting-service` (visible in CloudTrail and in the assumed-role ARN) and the STS default session duration of 1h. For S3-compatible object stores, the STS endpoint is set via `objectStore.s3.stsEndpoint`.

The token is provided via a projected `ServiceAccount` token volume. kubelet rotates it, and the SDK re-reads the file on every credential refresh:
```yaml
spec:
  serviceAccountName: diki-reporting-service
  volumes:
  - name: s3-token
    projected:
      sources:
      - serviceAccountToken:
          path: token
          audience: sts.amazonaws.com
          expirationSeconds: 3600
```

| | Static keys | ServiceAccount token |
|---|---|---|
| Credential | long-lived access key | short-lived JWT, exchanged for temporary STS credentials |
| Rotation | manual (update the Secret) | automatic |
| Object store requirements | any S3-compatible object store | `AssumeRoleWithWebIdentity` and trust in the token issuer (AWS, MinIO, Ceph RGW) |

Static keys work with any S3-compatible object store. The ServiceAccount token needs an STS endpoint that implements `AssumeRoleWithWebIdentity` and trusts the token issuer: AWS, MinIO (OpenID provider with a role policy; `role_arn` is required), Ceph RGW (OIDC provider and role). Object stores without STS (e.g. Cloudflare R2, the S3 APIs of GCS and OpenStack Swift) use static keys.

### Validation

Only the two scenarios above are supported. The service checks the file against an **allowlist** and refuses to start on anything else. Unknown or unsupported settings are rejected, never ignored. A denylist is not enough: the AWS SDK keeps adding credential sources (SSO, `credential_process`, and recently `login_session`), and each one would silently become supported.

**File structure**
- Exactly one section, `[default]`. No other profiles or sections.
- Any other section or key is a startup error that names the offending key.

**Allowed keys per scenario**

| Scenario | Allowed keys (all required) |
|---|---|
| Static keys | `aws_access_key_id`, `aws_secret_access_key` |
| ServiceAccount token | `role_arn`, `web_identity_token_file` |

- Keys from both scenarios, or the required keys of neither, are a startup error.
- These four keys are the complete list. Every other key is rejected, including those the SDK itself supports. Client settings such as region or endpoints belong in the service configuration (`objectStore.s3.*`), and session name and duration are fixed by the service, so each setting has exactly one source.

**Values**
- `role_arn`: a role ARN, `arn:<partition>:iam::<account>:role/<name>`; the account is empty for MinIO and Ceph.
- `web_identity_token_file`: an absolute path to a file that exists and is non-empty at startup.
- `objectStore.s3.stsEndpoint`: `https://` only, and only allowed with the ServiceAccount token.
- If `objectStore.s3.endpoint` is set and the ServiceAccount token is used, `objectStore.s3.stsEndpoint` is **required**. Otherwise the token would be sent to AWS STS instead of the S3-compatible object store's STS.

**No implicit credentials**
- The file is parsed by the service as raw INI, not passed to the SDK's config loader. The SDK's profile loader silently drops unknown keys, so it cannot be used to reject them.
- The service builds the AWS client configuration only from its own configuration: the credentials provider (`credentials.NewStaticCredentialsProvider` or `stscreds.NewWebIdentityRoleProvider`), `region`, `endpoint`, `stsEndpoint` and its own HTTP client. It never calls `config.LoadDefaultConfig`, which is the only part of the SDK that reads `AWS_*` environment variables and `~/.aws/*`.
- As a result, `AWS_*` environment variables, `~/.aws/*`, container credential endpoints and EC2 instance metadata (the **node's IAM role**) are never used, whatever the Pod's environment contains. A unit test covers this: with `AWS_*` variables set, the client still uses only the configured credentials and endpoints.

**Where validation happens**
- The service validates the file at startup and on every change. It is the only component that sees the actual file, so its checks are authoritative, also when it is deployed without the extension.
- The garden-class extension writes the file itself for the ServiceAccount token, so that file is always valid. For static keys, the extension may additionally check the operator's Secret on reconcile and report errors in the `Extension` status, so misconfiguration shows up before the service fails to start.

**At runtime**
- On a file change, the same rules apply again. Static keys are reloaded without a restart. Switching between scenarios requires a restart.
- An invalid file after a change is rejected: the service keeps the last valid credentials, logs the error and reports it as a metric (see [Health and monitoring](#health-and-monitoring)). It never falls back to other credential sources.
- An invalid file at startup makes the service exit, so the Pod goes into `CrashLoopBackOff`.

### IAM (AWS)

Trust policy: pin both `aud` and `sub`, so no other ServiceAccount can assume the role:
```json
{
  "Effect": "Allow",
  "Principal": { "Federated": "arn:aws:iam::123456789012:oidc-provider/<issuer>" },
  "Action": "sts:AssumeRoleWithWebIdentity",
  "Condition": {
    "StringEquals": {
      "<issuer>:aud": "sts.amazonaws.com",
      "<issuer>:sub": "system:serviceaccount:garden:diki-reporting-service"
    }
  }
}
```
The ServiceAccount issuer of the runtime cluster must serve public OIDC discovery (for a Gardener shoot: `authentication.gardener.cloud/issuer=managed`).

Pinning the ServiceAccount's UID (claim `kubernetes.io.serviceaccount.uid`) is not possible in an AWS trust policy. For OIDC providers that are not specifically supported, AWS only exposes `amr`, `aud`, `email`, `oaud` and `sub` as [condition keys](https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_policies_iam-condition-keys.html#condition-keys-wif). `sub` pins namespace and name. A ServiceAccount recreated with the same name would also match, but creating it requires write access to the runtime cluster's `garden` namespace, which already implies control over the service.

Permissions (same for both credential types): `s3:ListBucket` on the bucket, `s3:GetObject` and `s3:PutObject` on its objects. No `s3:DeleteObject`, because reports are immutable and retention is handled by a bucket lifecycle rule.

Bucket policy: reject every upload without `If-None-Match`, so an existing report can never be replaced, not even by a buggy or compromised service ([enforce conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes-enforce.html)):
```json
{
  "Sid": "DenyUploadsThatCouldOverwrite",
  "Effect": "Deny",
  "Principal": "*",
  "Action": "s3:PutObject",
  "Resource": "arn:aws:s3:::diki-reports/*",
  "Condition": {
    "Null": { "s3:if-none-match": "true" },
    "Bool": { "s3:ObjectCreationOperation": "true" }
  }
}
```
Together with the missing `s3:DeleteObject`, the bucket itself guarantees that stored reports are neither overwritten nor deleted by the service. The `ObjectCreationOperation` condition keeps multipart uploads working, because their part uploads cannot carry the header. Copy operations into the bucket are no longer possible; the service does not use them.

---

## <a name="ingest"></a>PUT /v1/reports/{complianceScanUID} — ingest

Ingest a diki compliance-scan report, keyed by the `ComplianceScan` UID.

Project and shoot are taken **entirely from the verified token claims** (`gardener.cloud.project`, `gardener.cloud.shoot`); the exporter needs nothing but the service URL and its token.

### Headers

- `Content-Type: application/json` *(required)*
- `Authorization: Bearer <workload-identity-jwt>` *(required)*
- `Content-Encoding: gzip` *(optional)*

### Request body

The raw diki report JSON (no envelope).

### Compression

Compression is optional and chosen by the client:

- no `Content-Encoding` (or `identity`): the body is plain JSON. This is what the diki-operator webhook output sends today, so it works without changes;
- `Content-Encoding: gzip`: the body is gzip-compressed JSON. The service decompresses it;
- any other `Content-Encoding`, including multiple encodings such as `gzip, gzip`: `415 Unsupported Media Type`.

Compression is a transport choice and does not affect the report: the service stores every report gzip-compressed, whatever the client sent.

### Size limits

One setting, `ingest.maxReportSize` (default 64Mi), is enforced at two points while reading, before anything is parsed or stored:

- **on the body as sent**, with `http.MaxBytesReader`. A larger `Content-Length` is rejected before the body is read. A gzip body is practically never larger than the JSON it contains, so no separate limit for compressed bodies is needed;
- **on the report after decompression**, by reading the decompressed stream through a limited reader. Without this, a small gzip body could decompress to gigabytes and exhaust the service's memory (a "gzip bomb"). Decompression is streamed, so stopping the read also stops decompression: at most `maxReportSize` bytes are ever produced. The service reads one byte more than the limit; if it gets it, the report is too large. A limited reader alone stops quietly at the limit and would hand on a cut-off report. The size field at the end of the gzip stream is set by the client and is not used.

Exceeding the limit returns `413 Content Too Large`; nothing is stored. The default is a suggestion and should be adjusted once report sizes from real landscapes are known.

### <a name="ingest-validation"></a>Validation

1. **Signature** — verified locally against the JWKS discovered from the configured issuer via OIDC discovery (`{issuer}/.well-known/openid-configuration` → `jwks_uri`), with key caching and refresh on unknown `kid`.
2. **Standard claims** — `exp` (not expired), `iss` (matches configured issuer), `aud` (intersection with configured audiences).
3. **Allowed identity** — pinned by `sub` (`gardener.cloud:workloadidentity:garden:<name>:<uid>`) or `gardener.cloud.workloadIdentity.{namespace,name,uid}`, matched against `allowedIdentities`. Namespace must be `garden`.
4. **Context claims present** — `gardener.cloud.shoot` **and** `gardener.cloud.project` must be present and non-empty.
5. **Report ID** — `{complianceScanUID}` validated as a UUID (no charset / path-traversal concern). The UID is trusted as sent by the exporter: the token already restricts it to its own shoot.

### Idempotency

The exporter retries on network errors, `429` and `5xx`, so the same report can arrive more than once. A retry must not create a duplicate or overwrite a stored report.

**First write wins.** Reports are immutable, and the first upload for a scan UID is the one that is kept:

- first upload of a scan UID: `201 Created`;
- any later upload for the same scan UID: `200 OK` with the same `Location`; nothing is written and the body is not compared.

Later uploads are always retries of the same report: the diki-run Job runs diki exactly once per `ComplianceScan` (`backoffLimit: 0`, `restartPolicy: Never`), and the exporter resends the report it already holds. A retry whose first attempt succeeded but whose response was lost therefore also gets `200`, not an error.

Immutability is enforced in two places:

- **by the bucket** (AWS): a bucket policy rejects uploads without `If-None-Match`, and the service has no `s3:DeleteObject` (see [IAM](#iam-aws)). Stored reports cannot be replaced or deleted through the service's credentials, whatever the service does;
- **by the service**, which writes with a conditional `PutObject` (`If-None-Match: *`) and maps S3's "already exists" (`412`) to `200`. This also settles concurrent uploads for the same scan UID: only the first write succeeds. AWS S3 and MinIO support conditional writes. For S3-compatible object stores without them, first write wins is best-effort, and the bucket cannot enforce immutability.

S3 Object Lock is not needed for this. With Object Lock, the bucket is versioned, and a second upload to the same key succeeds as a new version that readers then get. Object Lock remains an option for landscapes that require reports nobody can delete before a retention period ends.

**Scope.** The key contains the shoot UID from the token, so a scan UID only has to be unique per shoot. One shoot cannot hit or overwrite another shoot's report, even with a forged scan UID.

### Storage key

```
{projectName}/{projectUID}/{shootName}/{shootUID}/{complianceScanUID}.json.gz
```

Project and shoot segments come from the token claims, `{complianceScanUID}` from the path. Reports are stored gzip-compressed. Project namespace is also stored as object metadata.

### Responses

- `201 Created` — `Location: /v1/projects/{project}/shoots/{shoot}/reports/{complianceScanUID}`
- `200 OK` — a report for this scan UID is already stored (retry; first write wins)
- `400 Bad Request` — body not valid JSON, or `{complianceScanUID}` not a UUID
- `401 Unauthorized` — missing/invalid JWT (with `WWW-Authenticate: Bearer`)
- `403 Forbidden` — identity not allowed, or missing `shoot`/`project` claims
- `413 Content Too Large` — request body or decompressed report exceeds `ingest.maxReportSize` (see [size limits](#size-limits))
- `415 Unsupported Media Type` — unsupported `Content-Type` / `Content-Encoding`

---

## GET — retrieve

Retrieve reports as JSON. Authorized against the virtual resource `dikireports.authorization.extensions.gardener.cloud`, the same pattern as [oidc-apps-controller](https://github.com/gardener/oidc-apps-controller). The service does not read `Shoots`.

```
# list reports of a shoot name (across all its instances)
GET /v1/projects/{project}/shoots/{shoot}/reports?limit=20&continue=…[&shootUID=…]

# list reports of all shoots of a project
GET /v1/projects/{project}/reports?limit=20&continue=…

# single report
GET /v1/projects/{project}/shoots/{shoot}/reports/{id}
GET /v1/projects/{project}/shoots/{shoot}/reports/latest

# reports of a deleted project (operators only, see "Deleted projects")
GET /v1/projects/{project}/reports?projectUID={uid}
GET /v1/projects/{project}/shoots/{shoot}/reports?projectUID={uid}
GET /v1/projects/{project}/shoots/{shoot}/reports/{id}?projectUID={uid}
```

### Authentication & authorization

The caller's bearer token (a garden user token, e.g. forwarded by the dashboard) is identified with a `TokenReview` against the virtual garden, then authorized with a `SubjectAccessReview`:

| Request | SAR `resourceAttributes` (`group: authorization.extensions.gardener.cloud`, `resource: dikireports`) |
|---|---|
| `GET …/shoots/{shoot}/reports` | `namespace: <project ns>`, `name: {shoot}`, `verb: list` |
| `GET …/shoots/{shoot}/reports/{id}`, `/latest` | `namespace: <project ns>`, `name: {shoot}`, `verb: get` |
| `GET …/projects/{project}/reports` | `namespace: <project ns>`, no name, `verb: list` |
| any of the above with `?projectUID=` | `namespace: ""` (cluster-wide), `name: {shoot}` if present, `verb: get`/`list` as above |

The service resolves `{project}` to the live Project (`Project.spec.namespace`, UID) via a Project informer, then reads only under that Project's UID prefix. Reports of an earlier project with the same name are therefore never visible to the members of a new one.

It returns the same `403` whether the project does not exist or the SAR is denied, so authenticated users cannot probe which projects exist. Only callers with cluster-wide `dikireports` permission get `404` for a project that does not exist.

### Query parameters

- `limit`, `continue` — pagination (Kubernetes-style), newest first.
- `shootUID` — filter a shoot-name listing to a single instance.
- `projectUID` — read the reports of this project UID instead of resolving the live project. Requires cluster-wide permission (see [Deleted projects](#deleted-projects)).

### <a name="deleted-projects"></a>Deleted projects

Once a project is deleted, there is no project namespace, no RoleBinding and no reliable record of who its members were, so self-service access is not possible. Reports of deleted projects stay in storage until they expire (bucket lifecycle rule) and are available to **operators on request**:

1. A former project member asks the platform team, e.g. via a ticket.
2. The operator verifies out of band that the requester is entitled, e.g. was an owner of the deleted project.
3. The operator retrieves the reports through the API with `?projectUID=` and hands them over.

- **Same API, not direct S3 access**, so access is authenticated, authorized and audited like every other request.
- `?projectUID=` skips the live-project lookup and reads under `{project}/{projectUID}/` directly. The SAR is evaluated with `namespace: ""`, which namespaced grants (e.g. project admins) can never satisfy. Only the operators' ClusterRole (see [Permissions](#permissions)) and garden admins pass it.
- `?projectUID=` also works while the project exists, e.g. for support cases.
- The user documentation should recommend exporting reports before deleting a project.

### Representation

JSON only. Server-side HTML rendering is out of scope for the MVP. Consumers (the dashboard natively, or diki's renderer locally) render the JSON. HTML can be added later as a new `Accept: text/html` representation without changing paths or the JSON contract.

- Media type: `application/json` only. Missing `Accept`, `*/*`, `application/json` → JSON; anything else → `406`.
- Compression via `Accept-Encoding: gzip` (served directly from the stored gzip object); always send `Vary: Accept-Encoding`.
- `X-Content-Type-Options: nosniff`, so browsers never interpret report content (strings derived from the cluster) as HTML.
- `Cache-Control: private`, because access is per user; shared caches must not store reports.
- Single reports are immutable, so the report ID can serve as `ETag`: `W/"<complianceScanUID>"`. It is weak because the same report is served gzip-compressed or not, depending on `Accept-Encoding`. `If-None-Match` with a matching value returns `304 Not Modified` without a body.

### Responses

**List** — `200 OK`, newest first:
```json
{
  "items": [
    {
      "id": "…",
      "shoot": "my-shoot",
      "shootUID": "…",
      "createdAt": "2026-11-19T10:00:00Z"
    }
  ],
  "continue": "…"
}
```
Empty list returns `200` with `items: []` (not `404`). `createdAt` is the server receive time, not S3 `LastModified`. Consumers fetch a report by `id` for its contents.

- `shoot` is the shoot name from the ingest token's claims, also part of the storage key. It is needed mainly for the project-wide list, where reports of different shoots, including deleted ones, appear side by side and a shoot UID alone means nothing to users.
- **Not in the MVP: a per-report summary.** For example `rulesets` (`id`, `version`) and per-status rule counts (`passed`, `failed`, `warning`, `errored`, …). It would let the dashboard render a reports table without downloading every report. The service would compute it once on ingest and store it as object metadata or a small index object next to the report. Adding these fields later is non-breaking for clients.

**Single report** — `200 OK` (the diki report JSON). `latest` is the most recently received report across instances.

### Response codes

- `200 OK`
- `401 Unauthorized` — missing/invalid token (`WWW-Authenticate: Bearer`)
- `403 Forbidden` — SAR denied, or project does not exist (for callers without cluster-wide permission)
- `304 Not Modified` — single report, `If-None-Match` matches the `ETag`
- `404 Not Found` — unknown report ID; unknown project, only for callers with cluster-wide permission
- `406 Not Acceptable` — unsupported `Accept`

### Examples
```bash
# list a shoot's reports
curl -H "Authorization: Bearer $TOKEN" \
  https://diki-reports.ingress.garden.example.com/v1/projects/my-project/shoots/my-shoot/reports

# a specific report
curl -H "Authorization: Bearer $TOKEN" -H "Accept: application/json" \
  https://diki-reports.ingress.garden.example.com/v1/projects/my-project/shoots/my-shoot/reports/3f1c…

# latest report
curl -H "Authorization: Bearer $TOKEN" \
  https://diki-reports.ingress.garden.example.com/v1/projects/my-project/shoots/my-shoot/reports/latest
```

---

## <a name="health-and-monitoring"></a>Health and monitoring

Probes and alerts have different jobs. Probes tell Kubernetes whether to restart a Pod or send it traffic; they do not tell a human that something is wrong. Problems that need an operator are reported as metrics and alerts.

**Probes (`:8080`)**
- `/healthz` (liveness): the process is running and serving.
- `/readyz` (readiness): the process can serve requests. Configuration is loaded, the API listener is up, and the Project informer is synced.
- Readiness does **not** depend on the object store. All replicas would become unready at the same time, which turns an object store problem into a full outage of the API. Retrieval would fail with ingress errors instead of a meaningful response, and nothing would alert anyone. Instead, requests that need the object store fail with `503 Service Unavailable` while it is not reachable. The exporter retries on `5xx`.

**Metrics (`/metrics`)**
- `diki_reporting_service_object_store_up`: 1 if the last periodic `HeadBucket` succeeded, 0 otherwise.
- `diki_reporting_service_object_store_requests_total{operation, result}`: object store calls (`put`, `get`, `list`) by result.
- `diki_reporting_service_credentials_reload_errors_total` and `diki_reporting_service_credentials_last_reload_success_timestamp_seconds`: changes to `credentialsFile` that were rejected, and when the current credentials were loaded.
- `diki_reporting_service_requests_total{route, code}` and `diki_reporting_service_request_duration_seconds{route}`: API requests for ingest and retrieve.
- `diki_reporting_service_ingest_token_rejections_total{reason}`: rejected WorkloadIdentity tokens (`expired`, `audience`, `identity`, `missing_claims`, …). A steady rate points to a misconfigured seed or extension.

**Alerts**

The garden-class extension deploys a `ServiceMonitor` and a `PrometheusRule` labelled `prometheus: garden`, so the garden Prometheus in the runtime cluster scrapes the service and evaluates the rules, like for other runtime-garden components (e.g. gardener-discovery-server). Suggested rules:

| Alert | Condition (sketch) | Meaning |
|---|---|---|
| `DikiReportingServiceObjectStoreDown` | `object_store_up == 0` for 10m | Reports cannot be stored or retrieved. |
| `DikiReportingServiceCredentialsReloadFailing` | reload errors increased in the last 15m | A change to the object store credentials was rejected; the service still uses the previous ones. |
| `DikiReportingServiceIngestErrors` | ratio of `5xx` on ingest > 5% for 15m | Reports are being lost or delayed. |
| `DikiReportingServiceTokenRejections` | token rejections > 0 for 30m | Exporters cannot authenticate, e.g. a seed without the WI reference. |
| `DikiReportingServiceDown` | no scrape target up for 5m | The service is not running. |

Thresholds are starting points and are to be tuned on real landscapes.

---

## Permissions

Deployed into the virtual garden.

**Project admins and owners (default).** A ClusterRole granting `get`/`list` on `dikireports.authorization.extensions.gardener.cloud`, labelled `rbac.gardener.cloud/aggregate-to-project-member` (bound to the `admin` role; `owner` includes `admin`). **Viewers get no access** — reports enumerate cluster weaknesses. The `rbac.gardener.cloud/aggregate-to-extension-role: diki` label lets owners grant access explicitly to non-admins (e.g. security experts, team members, auditors, etc.) via the `extension:diki` project role.

**Operators (cluster-wide).** A ClusterRole + ClusterRoleBinding to a configured operator group. Garden admins with wildcard permissions pass the SAR anyway. Cluster-wide permission is required for `?projectUID=`, i.e. for reports of [deleted projects](#deleted-projects).

**The reporting service itself**, nothing more:
- `create` on `tokenreviews` and `subjectaccessreviews`;
- `get`/`list`/`watch` on `core.gardener.cloud/projects` (to resolve a namespace to the live project UID).
