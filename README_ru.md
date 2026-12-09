# mongo-provisioning-operator

[English](README.md)

Оператор подключается к уже запущенным серверам MongoDB и создаёт базы, пользователей, роли и Secret. Он не устанавливает MongoDB, не назначает primary и не снимает резервные копии. Шардированные кластеры и mongos не поддерживаются: ответ `hello` с `isdbgrid` завершает reconcile ошибкой.

Запись всегда идёт на текущий primary. По replica set пользователи и роли расходятся через oplog. У standalone один member, и он же primary.

## Совместимость

| Компонент | Поддерживаемые версии |
|---|---|
| Kubernetes | **1.34+** |
| Kubernetes (матрица CI / envtest) | 1.34, 1.35, 1.36, 1.37 |
| MongoDB (проверено integration-тестами) | 8.0 |
| Go (toolchain сборки) | 1.27.4 |

В Helm-чартах указано `kubeVersion: ">=1.34.0-0"`. CI гоняет unit и integration-тесты на envtest для Kubernetes 1.34–1.37.

## Пример

Платформа указывает оператору replica set и разрешает namespace `payments` создавать имена с префиксом `payments_`. Затем tenant запрашивает базу и учётную запись. Оператор создаёт их на найденном primary и записывает Secret рядом с приложением. Пароль генерируется и не хранится в custom resource.

### Учётка оператора в MongoDB

`MongoCluster.credentialsSecret` хранит пользователя MongoDB в `admin`. Создайте его на primary до применения кластера. Нужны роли `userAdminAnyDatabase` (управление пользователями тенантов), `readWriteAnyDatabase` (marker-коллекция `_mongo_provisioning`) и `clusterMonitor` (`listDatabases` / `hello`):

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

### Ресурсы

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

`kubectl get mongocluster` показывает выбранный primary. В Secret есть `USERNAME`, `PASSWORD`, `URI` и `TLS_URI`. `URI` перечисляет все member, кроме arbiter; `spec.secret.uri.dbName` задаёт path (default database). `TLS_URI` добавляет `tls=true` и путь к CA из `spec.secret.tls`.

Удаление `MongoDatabase` не удаляет базу. Удаление `MongoUser` удаляет текущую учётную запись и ту, что ещё удерживается в окне retention.

## Установка

cert-manager должен быть установлен заранее. Validating webhook отклоняет невалидные ресурсы (`failurePolicy: Fail`).

`mongo-provisioning-operator` содержит CRD, контроллер и validating webhook. Этого чарта достаточно. `mongo-provisioning-operator-crds` — те же CRD без оператора; его ставят первым, только если CRD ведут отдельно. При последующем `helm upgrade` Helm не обновляет CRD из каталога `crds/` этого чарта.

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

`MongoCluster` и `MongoTenant` создавайте в `mongo-provisioning-system`. В notes опубликованного релиза те же команды для registry этой версии. Поля, строка подключения и ротация пароля — в [docs/usage.ru.md](docs/usage.ru.md).

Тег `v*` запускает публикацию образа, OCI-чартов и GitHub release (`.github/workflows/release.yml`).

## Разработка

```bash
make test
make test-integration   # нужен Docker
make test-k8s-matrix             # unit-тесты на Kubernetes 1.34–1.37
make test-integration-k8s-matrix # integration-тесты на Kubernetes 1.34–1.37 (Docker)
make run
```

`make test-integration` поднимает официальные контейнеры `mongo:8.0`. Прогоняются клиент MongoDB (standalone и replica set из одного узла) и envtest-сценарий оператора: создание баз и пользователей, публикация и ротация Secret, tenant policy включая `SameNamespace`. Одну версию можно задать так: `ENVTEST_K8S_VERSION=1.34 make test`.
