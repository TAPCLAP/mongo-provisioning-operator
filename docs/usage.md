# Using the operator

[Русская версия](usage.ru.md)

API group: `mongo-provisioning.tapclap.com/v1alpha1`.

The operator reconciles four resources. Platform objects live in the operator namespace (the Helm release namespace, usually `mongo-provisioning-system`). Tenant objects live next to the application.

| Resource | Who writes it | What it does |
|---|---|---|
| `MongoCluster` | platform | Member addresses, admin Secret, and TLS for the operator connection |
| `MongoTenant` | platform | Which namespaces may create which database names, user prefixes, and roles |
| `MongoDatabase` | tenant | Ensures the database exists on the primary |
| `MongoUser` | tenant | Account in `admin`, roles, password, and a Secret in the same namespace |

A tenant names the cluster with `clusterRef` and never sees the admin Secret. `namespaceFrom` defaults to `OperatorNamespace`. `SameNamespace` reads a cluster from the same namespace as the object and does not apply `MongoTenant`.

## Install

Requires **Kubernetes 1.34+**. The Helm charts enforce `kubeVersion: ">=1.34.0-0"`. CI runs envtest against 1.34–1.37.

cert-manager must already be installed. The validating webhook rejects invalid resources (`failurePolicy: Fail`).

`mongo-provisioning-operator` includes the CRDs, the controller, and the validating webhook. Installing that chart is enough. `mongo-provisioning-operator-crds` is the same CRDs without the operator; install it first only when CRDs are managed separately. Helm does not upgrade CRDs from that chart's `crds/` directory on a later upgrade.

```bash
helm install mongo-provisioning-operator-crds \
  oci://ghcr.io/tapclap/charts/mongo-provisioning-operator-crds \
  --version 0.0.1

helm install mongo-provisioning-operator \
  oci://ghcr.io/tapclap/charts/mongo-provisioning-operator \
  --version 0.0.1 \
  --namespace mongo-provisioning-system \
  --create-namespace
```

Create `MongoCluster` and `MongoTenant` in the release namespace. A published release note has the same commands for that version. Push a `v*` tag to publish the image, OCI charts, and GitHub release.

## MongoCluster

`members` lists every mongod the operator probes. There is no field that marks a member as primary. An empty `replicaSet` means standalone and requires exactly one member. A non-empty `replicaSet` must match `hello.setName`.

The operator runs `hello` on each member with a direct connection. The primary is the only reachable member with `isWritablePrimary` that is not an arbiter. No writable member sets `NoPrimary`. More than one writable member sets `SplitBrain`. A reply of `msg: isdbgrid` sets Ready to False with reason `Mongos`. Arbiters are stored in status and omitted from connection URIs.

`status.primary` and the kubectl column `Primary` show the selected member. Database and user controllers write only to that member. Replica set writes use concern `majority`. Standalone writes use `w: 1`.

`credentialsSecret` holds the admin username and password. The keys default to `username` and `password`. Set `usernameKey` and `passwordKey` to read different data keys.

```yaml
spec:
  credentialsSecret:
    name: db1-admin
    usernameKey: MONGO_USER
    passwordKey: MONGO_PASSWORD
```

`spec.tls` is how the operator itself connects (`Disabled`, `Required`, or `SkipVerify`). It is not copied into the application URI.

Each member may set `attributes`, a map of strings. The operator copies it into secret templates and into `status.members` and `status.primary` on `MongoDatabase` and `MongoUser`. A key matches `^[A-Za-z][A-Za-z0-9]{0,63}$`, so a template can read it as `{{ .Primary.Attributes.publicHost }}`. A value is at most 253 characters. A member has at most 16 attributes.

## MongoTenant

`namespaces` lists the namespaces that may use the policy. `access` binds one cluster to database patterns, user-prefix patterns, and an allowlist of built-in roles. `quotas.maxDatabases` and `quotas.maxUsers` limit objects that use `OperatorNamespace`. `SameNamespace` objects are not counted. If any matching tenant omits a quota, that quota is unlimited. Otherwise the highest maximum applies.

The checks below apply when the database or user references a cluster in the operator namespace. `namespaceFrom: SameNamespace` does not consult `MongoTenant`.

Denied without a matching tenant grant:

- a namespace that is not listed in any `MongoTenant.spec.namespaces` in the operator namespace;
- a database or user name that does not match the patterns;
- a built-in role that is not on the allowlist;
- a role on a database that does not match the database patterns.

Always refused, even for `SameNamespace`:

- databases `admin`, `local`, and `config`;
- cluster roles such as `root`, `clusterAdmin`, and `readAnyDatabase`.

`status.orphanDatabases` lists databases on the primary that match a pattern and have no `MongoDatabase`. The operator does not delete them.

## Choose a cluster

```yaml
spec:
  clusterRef:
    name: db1
    namespaceFrom: OperatorNamespace
```

`namespaceFrom` defaults to `OperatorNamespace`. The operator reads that cluster only from the operator namespace and applies `MongoTenant`, including name, role, and quota checks.

`namespaceFrom: SameNamespace` is for a database that already lives in the application namespace, with its admin Secret beside it. Put `MongoCluster` in that same namespace. The database and user name it with `SameNamespace`. No `MongoTenant` is required. The operator does not fall back to the operator namespace, even when a cluster there has the same name. A cluster in the operator namespace is not opened by `SameNamespace`, and a cluster in the application namespace is not opened by `OperatorNamespace`.

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoCluster
metadata:
  name: app-mongo
  namespace: shop
spec:
  members:
    - name: app-1
      host: app-mongo.shop.svc
  credentialsSecret:
    name: app-mongo-admin
---
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoDatabase
metadata:
  name: shop-main
  namespace: shop
spec:
  clusterRef:
    name: app-mongo
    namespaceFrom: SameNamespace
  name: shop_main
---
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoUser
metadata:
  name: shop-app
  namespace: shop
spec:
  clusterRef:
    name: app-mongo
    namespaceFrom: SameNamespace
  username: shop_app
  roles:
    - database: shop_main
      role: readWrite
  secret:
    name: shop-app
    data:
      USERNAME: "{{ .Username }}"
      PASSWORD: "{{ .Password }}"
      PRIMARY_HOST: "{{ .Primary.Host }}"
```

A `MongoTenant` created outside the operator namespace grants nothing.

## MongoDatabase

`spec.name` is immutable, at most 64 bytes, and matches `^[A-Za-z_][A-Za-z0-9_-]*$`. The names `admin`, `local`, and `config` are rejected. If `listDatabases` on the primary does not contain the name, the operator creates the marker collection `_mongo_provisioning` so the database appears. It never runs `dropDatabase`. Deleting the object leaves the database in place.

`status.appliedOn` lists the primary name. `status.members` lists every cluster member with host, port, and attributes. `status.memberNames` is those names joined with commas. `status.primary` is the selected primary.

## MongoUser

Users are created in `admin`, so one account can hold roles on several databases. `authSource` in the Secret is `admin`. The mechanism is `SCRAM-SHA-256` by default, or `SCRAM-SHA-1`.

Roles are database-scoped built-ins: `read`, `readWrite`, `dbAdmin`, `dbOwner`, `userAdmin`. Cluster roles such as `root`, `clusterAdmin`, and `readAnyDatabase` are rejected.

`username` is immutable. Without `usernameSuffix` the MongoDB user name is `spec.username`. The password is set by `createUser` and is never changed. `password.rotateEvery`, `password.retention`, and a `password.generation` above 1 are rejected. If the Secret password disappears, the operator does not call `updateUser`. A password edited in the Secret is reported as `SecretDrift` and is not pushed to MongoDB.

With `usernameSuffix`, the prefix is `spec.username` and the operator appends random characters from `a-z0-9`. The default length is 4. The full name is at most 64 characters. Presence and length of the suffix are immutable. Tenant user patterns match the prefix. The full name is `status.username`.

### Password rotation

Rotation starts when `password.generation` increases or `password.rotateEvery` elapses. The operator creates a second user with a new suffix and the same roles, then points the Secret at that user. The previous user remains until `retention` (default `24h`, minimum `5m`). At most two accounts exist. A new rotation while the previous account is still retained drops the oldest account immediately. Role changes are applied to both accounts. The finalizer drops both immediately and does not wait for retention.

While the previous account exists, status reports `RotationInProgress`, `previousUsername`, and `retainedUntil`. Status stores the SHA-256 of the current password and never the password itself.

### Secret template

Supported template fields (Sprig helpers are available except `env`, `expandenv`, and `getHostByName`):

| Field | Meaning |
|---|---|
| `.Username` | Current account name |
| `.Password` | Current password |
| `.PreviousUsername` | Retained account name (empty outside retention) |
| `.PreviousPassword` | Retained password (empty outside retention) |
| `.AuthDatabase` | Always `admin` |
| `.AuthMechanism` | `SCRAM-SHA-256` or `SCRAM-SHA-1` |
| `.ReplicaSet` | Cluster replica set name (empty for standalone) |
| `.Cluster` | `MongoCluster` object name |
| `.URI` | Operator-built connection string without TLS query flags |
| `.TLS_URI` | `.URI` plus TLS query parameters from `spec.secret.tls` |
| `.PreviousURI` | Connection string for the retained account |
| `.PreviousTLS_URI` | TLS connection string for the retained account |
| `.Primary` | Selected writable member (`Name`, `Host`, `Port`, `Index`, `Attributes`) |
| `.Members` | Every member from the cluster spec (same fields) |
| `.Item` | Current member inside a `forEach: members` entry |
| `.Primary.Attributes.*` / `.Members[].Attributes.*` / `.Item.Attributes.*` | Member attributes from `MongoCluster.spec.members[].attributes` |

The operator writes these keys itself, over the template: `USERNAME`, `PASSWORD`, `URI`, `TLS_URI`. During retention it also writes `USERNAME_PREVIOUS`, `PASSWORD_PREVIOUS`, `URI_PREVIOUS`, and `TLS_URI_PREVIOUS`. After the previous user is dropped, the previous keys are removed. The Secret is labeled `app.kubernetes.io/managed-by=mongo-provisioning-operator` and owned by the `MongoUser`.

`.URI` is built by the operator. User and password are percent-encoded. Hosts are the members except arbiters, in spec order. There is no database path. The query contains `authSource=admin`, `authMechanism`, and `replicaSet` only for a replica set.

`.TLS_URI` is `.URI` plus `tls=true` and parameters from `spec.secret.tls`. An empty or omitted `caFile` becomes `tlsCAFile=/etc/ssl/certs/ca-certificates.crt`. `allowInvalidCertificates: true` adds `tlsAllowInvalidCertificates=true`. `allowInvalidHostnames` does the same for host names. `false` or an absent flag omits the parameter, so the driver verifies the certificate. `insecure: true` adds `tlsInsecure=true` and must not be combined with the `allowInvalid*` flags. `certificateKeyFile` adds `tlsCertificateKeyFile`. A key password is never placed in the URI.

Deleting a `MongoUser` drops the current account and any retained account, and deletes the application Secret.

## Conditions

`Ready` is True when the object is applied. `NoPrimary` and `SplitBrain` describe primary selection. `Authorized` is False when the tenant policy rejects the object. `SecretMissing` and `SecretSynced` describe the application Secret. `RotationInProgress` is True while a previous account is retained.

## Develop and test

```bash
make test              # unit + envtest (default Kubernetes from k8s.io/api)
make test-integration  # real mongo:8.0 + operator secret/tenancy scenarios (Docker)
make test-k8s-matrix             # unit tests for Kubernetes 1.34–1.37
make test-integration-k8s-matrix # integration tests for Kubernetes 1.34–1.37
make test-e2e          # Kind manager smoke tests
```

`make test-integration` starts official `mongo:8.0` containers. It checks that the operator creates databases and users, publishes and rotates application Secrets, enforces tenant patterns and quotas, and supports `SameNamespace`. Pass `ENVTEST_K8S_VERSION=1.34` (through 1.37) to pin one API-server version.
