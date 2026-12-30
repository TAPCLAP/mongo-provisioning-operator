# Использование оператора

[English version](usage.md)

API group: `mongo-provisioning.tapclap.com/v1alpha1`.

Оператор reconciles четыре ресурса. Платформенные объекты живут в namespace оператора (namespace Helm-релиза, обычно `mongo-provisioning-system`). Объекты тенанта — рядом с приложением.

| Ресурс | Кто пишет | Что делает |
|---|---|---|
| `MongoCluster` | платформа | Адреса members, admin Secret и TLS для подключения оператора |
| `MongoTenant` | платформа | Каким namespace можно создавать какие имена баз, префиксы пользователей и роли |
| `MongoDatabase` | тенант | Гарантирует, что база есть на primary |
| `MongoUser` | тенант | Учётка в `admin`, роли, пароль и Secret в том же namespace |

Тенант указывает кластер через `clusterRef` и не видит Secret администратора. `namespaceFrom` по умолчанию `OperatorNamespace`. `SameNamespace` читает кластер из namespace объекта и не применяет `MongoTenant`.

## Установка

Нужен **Kubernetes 1.34+**. Helm-чарты задают `kubeVersion: ">=1.34.0-0"`. CI гоняет envtest на 1.34–1.37.

cert-manager должен быть уже установлен. Validating webhook отклоняет невалидные ресурсы (`failurePolicy: Fail`).

`mongo-provisioning-operator` включает CRD, контроллер и validating webhook. Этого чарта достаточно. `mongo-provisioning-operator-crds` — те же CRD без оператора; ставьте его первым, только если CRD ведут отдельно. При последующем `helm upgrade` Helm не обновляет CRD из каталога `crds/` этого чарта.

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

`MongoCluster` и `MongoTenant` создавайте в namespace релиза. В notes опубликованного релиза — те же команды для этой версии. Тег `v*` публикует образ, OCI-чарты и GitHub release.

## MongoCluster

`MongoCluster` указывает оператору, куда подключаться к уже развёрнутому MongoDB. Сами mongod оператор не ставит.

В `spec` нужны адреса members и Secret с учёткой администратора (`authSource=admin`). Режим задаёт `spec.replicaSet`.

### Standalone

Опустите `replicaSet`. В `members` — ровно один хост.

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

Задайте имя набора в `replicaSet` — то же, что у MongoDB (`hello.setName`). В `members` перечислите все mongod набора, включая arbiters.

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

### Учётка оператора

`credentialsSecret` указывает Kubernetes Secret с логином и паролем учётки в MongoDB (`authSource=admin`). Ключи по умолчанию `username` и `password`; другие задайте через `usernameKey` / `passwordKey`.

Учётке нужны роли:

| Роль | Зачем |
|---|---|
| `userAdminAnyDatabase` | `createUser` / `updateUser` / `dropUser` и выдача ролей на базы тенантов |
| `readWriteAnyDatabase` | создание marker-коллекции `_mongo_provisioning`, если базы ещё нет |
| `clusterMonitor` | `listDatabases` и `hello` |

Создайте её на primary заранее (от root или другого userAdmin):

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

Затем положите те же имя и пароль в Secret и укажите его в `MongoCluster`:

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
# в MongoCluster.spec:
credentialsSecret:
  name: mongo1-admin
  # usernameKey: MONGO_USER
  # passwordKey: MONGO_PASSWORD
```

### TLS

`spec.tls` настраивает только подключение самого оператора к mongod. В URI для приложения это не копируется (для приложений — `MongoUser.spec.secret.tls` → `TLS_URI`). По умолчанию `mode: Disabled` — plaintext.

Пример кластера с проверкой сертификата сервера, своим CA и клиентским сертификатом (mTLS):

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

Опции `spec.tls`:

| Поле | Значения / смысл |
|---|---|
| `mode` | `Disabled` (по умолчанию) — без TLS; `Required` — TLS с проверкой сервера; `SkipVerify` — TLS без проверки сертификата |
| `caSecret` | Secret с PEM CA; ключ по умолчанию `ca.crt`. Только при `mode: Required`. Дополняет system trust store. Взаимоисключающе с `caConfigMap` |
| `caConfigMap` | ConfigMap с тем же PEM CA (`data` или `binaryData`). Только при `mode: Required`. Взаимоисключающе с `caSecret` |
| `clientSecret` | Secret с `tls.crt` и `tls.key` для mTLS. Допустимо при `Required` и `SkipVerify` |
| `serverName` | Имя для проверки сертификата и SNI. Пустое — берётся `host` каждого member |

Без `caSecret` / `caConfigMap` при `Required` оператор доверяет системному CA в своём pod.

### Атрибуты member

У member можно задать `attributes` — произвольные строки для шаблона Secret и status у `MongoDatabase` / `MongoUser`. В шаблоне: `{{ .Primary.Attributes.publicHost }}`. Ключ — `^[A-Za-z][A-Za-z0-9]{0,63}$`, значение не длиннее 253 символов, не больше 16 атрибутов на member.

### Как работает

Оператор опрашивает каждый member командой `hello` и выбирает один writable primary. Результат — в `status.primary` и в колонке `Primary`. Базы и пользователи создаются только на этом member.

Подключение всегда прямое к одному host (`directConnection=true`): при опросе — к каждому member, при записи — к primary. Multi-host URI с `replicaSet=` оператор себе не строит; он появляется только в Secret приложения.

Write concern: для replica set — `majority`, для standalone — `w: 1`. Arbiters попадают в status, но не в URI приложения. Нет writable — `NoPrimary`. Больше одного writable — `SplitBrain`. Ответ `msg: isdbgrid` (mongos) — Ready=False с reason `Mongos`.

## MongoTenant

`MongoTenant` задаёт, каким namespace приложения можно пользоваться кластером из namespace оператора: какие имена баз и префиксы пользователей разрешены и какие built-in роли можно выдавать.

Создавайте объект в namespace оператора. В `namespaces` перечислите namespace тенантов. В `access` укажите кластер, паттерны баз, паттерны префиксов пользователей и allowlist ролей. При необходимости ограничьте число объектов квотами `quotas.maxDatabases` / `quotas.maxUsers`.

У `databases` и `users` поле `type` задаёт, как читать `patterns`: `Glob` (по умолчанию, `*` и `?`) или `Regex` (Go RE2 на всё имя). Достаточно одного совпавшего паттерна. Для пользователей паттерн сверяется с `spec.username` (префикс до suffix).

В `roles` — allowlist ролей, которые `MongoUser` может получить на базы из паттернов. Допустимы только database-scoped built-ins: `read`, `readWrite`, `dbAdmin`, `dbOwner`, `userAdmin`. Cluster-роли (`root`, `clusterAdmin`, `readAnyDatabase` и т.п.) указать нельзя. Пустой `roles` не разрешает ни одной роли.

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

### Как работает

Политика применяется, когда `MongoDatabase` / `MongoUser` ссылаются на кластер через `namespaceFrom: OperatorNamespace`. Для `SameNamespace` `MongoTenant` не читается.

Без подходящего grant запрещены: namespace вне списка, имя базы/пользователя вне паттернов, роль вне allowlist, роль на базе вне паттернов баз. Всегда запрещены базы `admin` / `local` / `config` и cluster-роли вроде `root` (в том числе при `SameNamespace`).

Квоты считаются только для объектов с `OperatorNamespace`. Если хотя бы один подходящий tenant не задаёт квоту — лимита нет; иначе берётся наибольший максимум. `status.orphanDatabases` — базы на primary под паттерн без `MongoDatabase`; оператор их не удаляет. Tenant вне namespace оператора ничего не разрешает.

## Выбор кластера

У `MongoDatabase` и `MongoUser` кластер задаётся через `clusterRef`.

### OperatorNamespace (по умолчанию)

Кластер читается из namespace оператора. Действует `MongoTenant`.

```yaml
spec:
  clusterRef:
    name: mongo1
    namespaceFrom: OperatorNamespace
```

### SameNamespace

Кластер и admin Secret лежат в том же namespace, что база и пользователь. `MongoTenant` не нужен. Имя ищется только в этом namespace — без fallback в namespace оператора.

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

`spec.name` immutable, не длиннее 64 байт, и совпадает с `^[A-Za-z_][A-Za-z0-9_-]*$`. Имена `admin`, `local` и `config` отклоняются. Если `listDatabases` на primary не содержит имя, оператор создаёт marker-коллекцию `_mongo_provisioning`. `dropDatabase` не вызывается. Удаление объекта базу не трогает.

## MongoUser

`MongoUser` создаёт учётку в `admin`, выдаёт роли на базы и публикует пароль в Secret рядом с объектом. Роли — built-ins: `read`, `readWrite`, `dbAdmin`, `dbOwner`, `userAdmin`.

### Простой Secret

Оператор всегда пишет в Secret ключи `USERNAME`, `PASSWORD`, `URI` и `TLS_URI`. В `secret.data` добавьте свои ключи — шаблоны Go (доступен Sprig, кроме `env`, `expandenv` и `getHostByName`).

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

### Атрибуты member и ключи на каждый host

Если у members в `MongoCluster` заданы `attributes`, их можно читать в шаблоне. `secret.entries` с `forEach: members` добавляет по одному ключу на каждый member; внутри доступен `.Item`.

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

### Ротация пароля

Для ротации нужен `usernameSuffix`: оператор дописывает случайные `a-z0-9` к `username`. Ротация — по `password.generation` или по расписанию `password.rotateEvery`. Пока живёт предыдущая учётка, в Secret есть ключи `*_PREVIOUS`.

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

### Поля шаблона

| Поле | Смысл |
|---|---|
| `.Username` | Текущее имя учётки |
| `.Password` | Текущий пароль |
| `.PreviousUsername` | Предыдущее имя (пусто вне retention) |
| `.PreviousPassword` | Предыдущий пароль (пусто вне retention) |
| `.AuthDatabase` | Всегда `admin` |
| `.AuthMechanism` | `SCRAM-SHA-256` или `SCRAM-SHA-1` |
| `.ReplicaSet` | Имя replica set (пусто для standalone) |
| `.Cluster` | Имя объекта `MongoCluster` |
| `.URI` | Строка подключения без TLS-флагов |
| `.TLS_URI` | `.URI` плюс TLS-параметры из `spec.secret.tls` |
| `.URINoCreds` | `.URI` без логина, пароля и `authMechanism` |
| `.TLS_URINoCreds` | `.TLS_URI` без логина, пароля и `authMechanism` |
| `.PreviousURI` | URI предыдущей учётки |
| `.PreviousTLS_URI` | TLS URI предыдущей учётки |
| `.Primary` | Выбранный writable member (`Name`, `Host`, `Port`, `Index`, `Attributes`) |
| `.Members` | Все member из spec кластера (те же поля) |
| `.Item` | Текущий member внутри `forEach: members` |
| `.Primary.Attributes.*` / `.Members[].Attributes.*` / `.Item.Attributes.*` | Атрибуты member из `MongoCluster.spec.members[].attributes` |

### Как работает

Учётки MongoDB создаются в базе `admin`. В application Secret (имя из `spec.secret.name`) строки `URI` / `TLS_URI` всегда содержат query-параметр `authSource=admin`.

Без `spec.usernameSuffix` имя учётки совпадает с `spec.username`, и пароль после первого `createUser` оператор больше не меняет. С `spec.usernameSuffix` к `spec.username` дописывается случайный суффикс; полное имя видно в `status.username`, а паттерны `MongoTenant` сверяются с префиксом `spec.username`. Поля `spec.username`, а также наличие и длина `spec.usernameSuffix`, immutable.

При ротации оператор создаёт вторую учётку с новым суффиксом и теми же ролями, затем обновляет application Secret. Предыдущая учётка живёт до `spec.password.retention` (по умолчанию `24h`, минимум `5m`). Одновременно не больше двух учёток. Finalizer удаляет обе сразу.

Ключи `USERNAME`, `PASSWORD`, `URI`, `TLS_URI` (и `*_PREVIOUS` при retention) оператор пишет сам, поверх шаблона. `URI` — все member кроме arbiters; в query — `authSource`, `authMechanism` и `replicaSet` для replica set. По умолчанию path пустой (`…/?…`). `spec.secret.uri.dbName` пишет default database в path (`…/db-name?…`); `authSource` при этом остаётся `admin`. `TLS_URI` добавляет параметры из `spec.secret.tls`. Secret помечается `app.kubernetes.io/managed-by=mongo-provisioning-operator` и принадлежит `MongoUser`. Удаление объекта дропает учётки и Secret.

## Conditions

`Ready` = True, когда объект применён. `NoPrimary` и `SplitBrain` описывают выбор primary. `Authorized` = False, когда tenant policy отклоняет объект. `SecretMissing` и `SecretSynced` описывают application Secret. `RotationInProgress` = True, пока живёт предыдущая учётка.

## Разработка и тесты

```bash
make test              # unit + envtest (по умолчанию Kubernetes из k8s.io/api)
make test-integration  # реальный mongo:8.0 + сценарии Secret/tenancy (Docker)
make test-k8s-matrix             # unit-тесты для Kubernetes 1.34–1.37
make test-integration-k8s-matrix # integration-тесты для Kubernetes 1.34–1.37
make test-e2e          # smoke менеджера на Kind
```

`make test-integration` поднимает официальные контейнеры `mongo:8.0`. Проверяется создание баз и пользователей, публикация и ротация Secret, tenant-паттерны и квоты, а также `SameNamespace`. Версию API-server задаёт `ENVTEST_K8S_VERSION=1.34` (до 1.37).
