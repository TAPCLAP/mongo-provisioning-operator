# mongo-provisioning-operator

[Русский](README_ru.md)

The operator connects to MongoDB servers that are already running and creates databases, users, roles, and Kubernetes Secrets. It does not install MongoDB, choose a new primary, or take backups. Sharded clusters and mongos are outside its scope: a `hello` reply of `isdbgrid` fails reconciliation.

Writes always go to the current primary. Replica set members receive users and roles through the oplog. A standalone deployment has one member, and that member is the primary.

## Compatibility

| Component | Supported versions |
|---|---|
| Kubernetes | **1.34+** |
| Kubernetes (CI envtest matrix) | 1.34, 1.35, 1.36, 1.37 |
| MongoDB (integration-tested) | 8.0 |
| Go (build toolchain) | 1.27.4 |

The Helm charts set `kubeVersion: ">=1.34.0-0"`. CI runs unit and integration tests against envtest binaries for Kubernetes 1.34–1.37.

## Example

The platform points the operator at a replica set and allows the `payments` namespace to create names that start with `payments_`. The tenant then asks for a database and an account. The operator creates both on the detected primary and writes a Secret next to the application. The password is generated and is not stored in the custom resource.

### Operator MongoDB account

`MongoCluster.credentialsSecret` holds a MongoDB user in `admin`. Create that user on the primary before applying the cluster. It needs `userAdminAnyDatabase` (manage tenant users), `readWriteAnyDatabase` (create the `_mongo_provisioning` marker collection), and `clusterMonitor` (`listDatabases` / `hello`):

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

### Resources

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
---
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoTenant
metadata:
  name: payments
  namespace: mongo-provisioning-system
spec:
  namespaces:
    - payments
  access:
    - cluster: mongo1
      databases:
        patterns:
          - payments_*
      users:
        patterns:
          - payments_*
      roles:
        - readWrite
---
apiVersion: mongo-provisioning.tapclap.com/v1alpha1
kind: MongoDatabase
metadata:
  name: payments-app
  namespace: payments
spec:
  clusterRef:
    name: mongo1
  name: payments_app
---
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
  password:
    retention: 24h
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
      USERNAME: "{{ .Username }}"
      PASSWORD: "{{ .Password }}"
      PRIMARY_HOST: "{{ .Primary.Host }}"
      URI: "{{ .URI }}"
      TLS_URI: "{{ .TLS_URI }}"
```

`kubectl get mongocluster` shows the selected primary. The Secret contains `USERNAME`, `PASSWORD`, `URI`, and `TLS_URI`. `URI` lists every member except arbiters; `spec.secret.uri.dbName` sets the path (default database). `TLS_URI` adds `tls=true` and the CA path from `spec.secret.tls`.

Deleting a `MongoDatabase` does not drop the database. Deleting a `MongoUser` drops the current account and any account still inside the retention window.

## Install

cert-manager must already be installed. The validating webhook rejects invalid resources (`failurePolicy: Fail`).

`mongo-provisioning-operator` includes the CRDs, the controller, and the validating webhook. Installing that chart is enough. `mongo-provisioning-operator-crds` is the same CRDs without the operator; install it first only when CRDs are managed on their own. Helm does not upgrade CRDs from that chart's `crds/` directory on a later upgrade.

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

Create `MongoCluster` and `MongoTenant` in `mongo-provisioning-system`. A published release note contains the same commands for the registry that built that version. See [docs/usage.md](docs/usage.md) for the fields, the connection string, and password rotation.

Push a `v*` tag to publish the image, OCI charts, and GitHub release (`.github/workflows/release.yml`).

## Develop

```bash
make test
make test-integration   # requires Docker
make test-k8s-matrix             # unit tests on Kubernetes 1.34–1.37
make test-integration-k8s-matrix # integration tests on Kubernetes 1.34–1.37 (Docker)
make run
```

`make test-integration` starts official `mongo:8.0` containers. It exercises the MongoDB client (standalone and a one-node replica set) and an envtest operator path that creates databases, users, and application Secrets, rotates passwords, and enforces tenant policy including `SameNamespace`. Override a single version with `ENVTEST_K8S_VERSION=1.34 make test`.
