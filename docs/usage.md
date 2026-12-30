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

`MongoCluster` tells the operator how to reach an already deployed MongoDB. The operator does not install mongod.

Provide member addresses and a Secret with an admin account (`authSource=admin`). `spec.replicaSet` selects the mode.

### Standalone

Omit `replicaSet`. Put exactly one host in `members`.

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoCluster
metadata:
  name: app-mongo
  namespace: mongo-provisioning-system
spec:
  members:
    - name: app-1
      host: app-mongo.shop.svc
  credentialsSecret:
    name: app-mongo-admin
```

### Replica set

Set `replicaSet` to the MongoDB set name (`hello.setName`). List every mongod in the set under `members`, including arbiters.

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoCluster
metadata:
  name: mongo1
  namespace: mongo-provisioning-system
spec:
  replicaSet: rs0
  members:
    - name: mongo1-1
      host: mongo1-1.internal
    - name: mongo1-2
      host: mongo1-2.internal
    - name: mongo1-3
      host: mongo1-3.internal
  credentialsSecret:
    name: mongo1-admin
```

### Operator account

`credentialsSecret` names the Kubernetes Secret with the MongoDB account login and password (`authSource=admin`). The keys default to `username` and `password`; override them with `usernameKey` / `passwordKey`.

That account needs these roles:

| Role | Why |
|---|---|
| `userAdminAnyDatabase` | `createUser` / `updateUser` / `dropUser` and granting roles on tenant databases |
| `readWriteAnyDatabase` | creating the `_mongo_provisioning` marker collection when a database is missing |
| `clusterMonitor` | `listDatabases` and `hello` |

Create it on the primary ahead of time (as root or another userAdmin):

```javascript
use admin
db.createUser({
  user: "operator",
  pwd: "replace-me",
  roles: [
    { role: "userAdminAnyDatabase", db: "admin" },
    { role: "readWriteAnyDatabase", db: "admin" },
    { role: "clusterMonitor", db: "admin" }
  ]
})
```

Put the same username and password in a Secret and point `MongoCluster` at it:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: mongo1-admin
  namespace: mongo-provisioning-system
stringData:
  username: operator
  password: replace-me
---
# in MongoCluster.spec:
credentialsSecret:
  name: mongo1-admin
  # usernameKey: MONGO_USER
  # passwordKey: MONGO_PASSWORD
```

### TLS

`spec.tls` configures only the operator's connection to mongod. It is not copied into the application URI (apps use `MongoUser.spec.secret.tls` → `TLS_URI`). The default is `mode: Disabled` (plaintext).

Example with server certificate verification, a custom CA, and a client certificate (mTLS):

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoCluster
metadata:
  name: mongo1
  namespace: mongo-provisioning-system
spec:
  replicaSet: rs0
  members:
    - name: mongo1-1
      host: mongo1-1.internal
    - name: mongo1-2
      host: mongo1-2.internal
    - name: mongo1-3
      host: mongo1-3.internal
  credentialsSecret:
    name: mongo1-admin
  tls:
    mode: Required
    caSecret:
      name: mongo1-ca
      key: ca.crt
    clientSecret:
      name: mongo1-client-tls
    serverName: mongo1.internal
```

`spec.tls` options:

| Field | Values / meaning |
|---|---|
| `mode` | `Disabled` (default) — no TLS; `Required` — TLS with server verification; `SkipVerify` — TLS without verifying the certificate |
| `caSecret` | Secret with a PEM CA bundle; key defaults to `ca.crt`. Only with `mode: Required`. Appended to the system trust store. Mutually exclusive with `caConfigMap` |
| `caConfigMap` | ConfigMap with the same PEM CA (`data` or `binaryData`). Only with `mode: Required`. Mutually exclusive with `caSecret` |
| `clientSecret` | Secret with `tls.crt` and `tls.key` for mTLS. Allowed with `Required` and `SkipVerify` |
| `serverName` | Name used for certificate verification and SNI. Empty uses each member `host` |

Without `caSecret` / `caConfigMap` under `Required`, the operator trusts the system CA bundle in its pod.

A member may set `attributes` — string values for secret templates and for `status` on `MongoDatabase` / `MongoUser`. In a template: `{{ .Primary.Attributes.publicHost }}`. A key matches `^[A-Za-z][A-Za-z0-9]{0,63}$`, a value is at most 253 characters, and a member has at most 16 attributes.

### How it works

The operator runs `hello` against each member and picks one writable primary. The result is in `status.primary` and the `Primary` column. Databases and users are created only on that member.

Connections are always direct to one host (`directConnection=true`): each member when probing, the primary when writing. The operator does not build a multi-host URI with `replicaSet=` for itself; that form appears only in the application Secret.

Write concern is `majority` for a replica set and `w: 1` for standalone. Arbiters appear in status but not in the application URI. No writable member sets `NoPrimary`. More than one writable member sets `SplitBrain`. A `msg: isdbgrid` reply (mongos) sets Ready=False with reason `Mongos`.

## MongoTenant

`MongoTenant` controls which application namespaces may use a cluster in the operator namespace: allowed database names, user-name prefixes, and built-in roles.

Create the object in the operator namespace. List tenant namespaces in `namespaces`. Under `access`, name the cluster, database patterns, user-prefix patterns, and an allowlist of roles. Optionally cap object counts with `quotas.maxDatabases` / `quotas.maxUsers`.

On `databases` and `users`, `type` selects how `patterns` are matched: `Glob` (default, `*` and `?`) or `Regex` (Go RE2 against the whole name). One matching pattern is enough. For users the pattern is checked against `spec.username` (the prefix before any suffix).

`roles` is the allowlist of roles a `MongoUser` may receive on databases that match the patterns. Only database-scoped built-ins are accepted: `read`, `readWrite`, `dbAdmin`, `dbOwner`, `userAdmin`. Cluster roles (`root`, `clusterAdmin`, `readAnyDatabase`, and similar) cannot be listed. An empty `roles` list allows no roles.

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoTenant
metadata:
  name: payments
  namespace: mongo-provisioning-system
spec:
  namespaces:
    - payments
  quotas:
    maxDatabases: 10
    maxUsers: 20
  access:
    - cluster: mongo1
      databases:
        type: Glob
        patterns:
          - payments_*
      users:
        type: Regex
        patterns:
          - '^payments_[a-z]+$'
      roles:
        - read
        - readWrite
        - dbOwner
```

### How it works

The policy applies when `MongoDatabase` / `MongoUser` reference a cluster with `namespaceFrom: OperatorNamespace`. `SameNamespace` does not consult `MongoTenant`.

Without a matching grant, these are denied: a namespace not on the list, a database or user name outside the patterns, a role outside the allowlist, or a role on a database outside the database patterns. Databases `admin` / `local` / `config` and cluster roles such as `root` are always refused (including for `SameNamespace`).

Quotas count only `OperatorNamespace` objects. If any matching tenant omits a quota, that quota is unlimited; otherwise the highest maximum applies. `status.orphanDatabases` lists primary databases that match a pattern but have no `MongoDatabase`; the operator does not delete them. A tenant outside the operator namespace grants nothing.

## Choose a cluster

`MongoDatabase` and `MongoUser` name the cluster with `clusterRef`.

### OperatorNamespace (default)

The cluster is read from the operator namespace. `MongoTenant` applies.

```yaml
spec:
  clusterRef:
    name: mongo1
    namespaceFrom: OperatorNamespace
```

### SameNamespace

The cluster and admin Secret live in the same namespace as the database and user. No `MongoTenant` is required. The name is resolved only in that namespace — no fallback to the operator namespace.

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

## MongoDatabase

`spec.name` is immutable, at most 64 bytes, and matches `^[A-Za-z_][A-Za-z0-9_-]*$`. The names `admin`, `local`, and `config` are rejected. If `listDatabases` on the primary does not contain the name, the operator creates the marker collection `_mongo_provisioning` so the database appears. It never runs `dropDatabase`. Deleting the object leaves the database in place.

`status.appliedOn` lists the primary name. `status.members` lists every cluster member with host, port, and attributes. `status.memberNames` is those names joined with commas. `status.primary` is the selected primary.

## MongoUser

`MongoUser` creates an account in `admin`, grants roles on databases, and publishes the password in a Secret next to the object. Roles are built-ins: `read`, `readWrite`, `dbAdmin`, `dbOwner`, `userAdmin`.

### Basic Secret

The operator always writes `USERNAME`, `PASSWORD`, `URI`, and `TLS_URI` into the Secret. Add your own keys under `secret.data` as Go templates (Sprig is available except `env`, `expandenv`, and `getHostByName`).

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoUser
metadata:
  name: payments-app
  namespace: payments
spec:
  clusterRef:
    name: mongo1
  username: payments_app
  roles:
    - database: payments_app
      role: readWrite
  secret:
    name: payments-app
    data:
      PRIMARY_HOST: "{{ .Primary.Host }}"
      PRIMARY_PORT: "{{ .Primary.Port }}"
      AUTH_DATABASE: "{{ .AuthDatabase }}"
      AUTH_MECHANISM: "{{ .AuthMechanism }}"
```

### Member attributes and per-host keys

When members in `MongoCluster` set `attributes`, templates can read them. `secret.entries` with `forEach: members` adds one key per member; inside the templates, `.Item` is the current member.

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoUser
metadata:
  name: payments-app
  namespace: payments
spec:
  clusterRef:
    name: mongo1
  username: payments_app
  roles:
    - database: payments_app
      role: readWrite
  secret:
    name: payments-app
    data:
      PUBLIC_HOST: "{{ .Primary.Attributes.publicHost }}"
      PRIMARY_HOST: "{{ .Primary.Host }}"
    entries:
      - forEach: members
        key: "MEMBER_{{ .Item.Index }}_HOST"
        value: "{{ .Item.Host }}"
      - forEach: members
        key: "{{ .Item.Name | upper }}_PUBLIC"
        value: "{{ .Item.Attributes.publicHost }}"
```

### Password rotation

Rotation needs `usernameSuffix`: the operator appends random `a-z0-9` characters to `username`. Rotate by bumping `password.generation` or on a `password.rotateEvery` schedule. While the previous account is retained, the Secret also has `*_PREVIOUS` keys.

```yaml
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoUser
metadata:
  name: payments-app
  namespace: payments
spec:
  clusterRef:
    name: mongo1
  username: payments_app
  usernameSuffix:
    length: 4
  authMechanism: SCRAM-SHA-256
  password:
    retention: 24h
    rotateEvery: 168h
  roles:
    - database: payments_app
      role: readWrite
  secret:
    name: payments-app
    uri:
      dbName: payments_app
    tls:
      caFile: /etc/ssl/certs/ca-certificates.crt
    data:
      PRIMARY_HOST: "{{ .Primary.Host }}"
      PREVIOUS_USERNAME: "{{ .PreviousUsername }}"
      URI: "{{ .URI }}"
      TLS_URI: "{{ .TLS_URI }}"
```

### Template fields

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
| `.URINoCreds` | `.URI` without user, password, and `authMechanism` |
| `.TLS_URINoCreds` | `.TLS_URI` without user, password, and `authMechanism` |
| `.PreviousURI` | Connection string for the retained account |
| `.PreviousTLS_URI` | TLS connection string for the retained account |
| `.Primary` | Selected writable member (`Name`, `Host`, `Port`, `Index`, `Attributes`) |
| `.Members` | Every member from the cluster spec (same fields) |
| `.Item` | Current member inside a `forEach: members` entry |
| `.Primary.Attributes.*` / `.Members[].Attributes.*` / `.Item.Attributes.*` | Member attributes from `MongoCluster.spec.members[].attributes` |

### How it works

MongoDB accounts are created in the `admin` database. In the application Secret (name from `spec.secret.name`), the `URI` / `TLS_URI` values always include the query parameter `authSource=admin`.

Without `spec.usernameSuffix`, the account name is exactly `spec.username`, and the operator never changes the password after the first `createUser`. With `spec.usernameSuffix`, a random suffix is appended to `spec.username`; the full name is in `status.username`, and `MongoTenant` patterns match the `spec.username` prefix. `spec.username`, and whether `spec.usernameSuffix` is set and its length, are immutable.

On rotation the operator creates a second account with a new suffix and the same roles, then updates the application Secret. The previous account remains until `spec.password.retention` (default `24h`, minimum `5m`). At most two accounts exist. The finalizer drops both immediately.

The operator always writes `USERNAME`, `PASSWORD`, `URI`, and `TLS_URI` (and `*_PREVIOUS` during retention) over the template. `URI` lists every member except arbiters; the query has `authSource`, `authMechanism`, and `replicaSet` for a replica set. By default the URI path is empty (`…/?…`). Set `spec.secret.uri.dbName` to put a default database in the path (`…/db-name?…`); this does not change `authSource` (always `admin`). `TLS_URI` adds parameters from `spec.secret.tls`. An empty or omitted `caFile` becomes `tlsCAFile=/etc/ssl/certs/ca-certificates.crt`. `allowInvalidCertificates` / `allowInvalidHostnames` / `insecure` / `certificateKeyFile` map to the matching URI flags; a key password is never placed in the URI. The Secret is labeled `app.kubernetes.io/managed-by=mongo-provisioning-operator` and owned by the `MongoUser`. Deleting the object drops the accounts and the Secret.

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
