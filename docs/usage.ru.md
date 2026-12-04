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

`members` перечисляет все mongod, которые оператор пробирует. Поля «это primary» в spec нет. Пустой `replicaSet` — standalone и ровно один member. Непустой `replicaSet` должен совпасть с `hello.setName`.

Оператор делает `hello` на каждый member прямым подключением. Primary — единственный достижимый member с `isWritablePrimary`, который не arbiter. Нет writable — `NoPrimary`. Больше одного writable — `SplitBrain`. Ответ `msg: isdbgrid` ставит Ready=False с reason `Mongos`. Arbiters пишутся в status и не попадают в URI.

`status.primary` и колонка `Primary` показывают выбранный member. Контроллеры баз и пользователей пишут только туда. Для replica set write concern — `majority`, для standalone — `w: 1`.

`credentialsSecret` хранит имя и пароль администратора. Ключи по умолчанию — `username` и `password`. `usernameKey` и `passwordKey` задают другие ключи.

```yaml
spec:
  credentialsSecret:
    name: db1-admin
    usernameKey: MONGO_USER
    passwordKey: MONGO_PASSWORD
```

`spec.tls` описывает, как подключается сам оператор (`Disabled`, `Required` или `SkipVerify`). В URI приложения это не копируется.

У member можно задать `attributes` — набор строк. Оператор копирует их в шаблон секрета и в `status.members` / `status.primary` у `MongoDatabase` и `MongoUser`. Ключ совпадает с `^[A-Za-z][A-Za-z0-9]{0,63}$`, поэтому в шаблоне его читают как `{{ .Primary.Attributes.publicHost }}`. Значение — не длиннее 253 символов. У одного member не больше 16 атрибутов.

## MongoTenant

`namespaces` перечисляет namespace, которым разрешена политика. `access` связывает один кластер с паттернами баз, паттернами префиксов пользователей и allowlist встроенных ролей. `quotas.maxDatabases` и `quotas.maxUsers` ограничивают объекты с `OperatorNamespace`. Объекты `SameNamespace` не считаются. Если хотя бы один подходящий tenant не задаёт квоту, она не ограничена. Иначе действует наибольший максимум.

Проверки ниже действуют, когда база или пользователь ссылаются на кластер в namespace оператора. `namespaceFrom: SameNamespace` не смотрит на `MongoTenant`.

Без подходящего tenant grant запрещено:

- namespace, которого нет ни в одном `MongoTenant.spec.namespaces` в namespace оператора;
- имя базы или пользователя вне паттернов;
- роль вне allowlist;
- роль на базе, которая не подходит под паттерны баз.

Всегда запрещено, в том числе для `SameNamespace`:

- базы `admin`, `local` и `config`;
- cluster-роли вроде `root`, `clusterAdmin`, `readAnyDatabase`.

`status.orphanDatabases` перечисляет базы на primary, которые подходят под паттерн, но не имеют `MongoDatabase`. Оператор их не удаляет.

## Выбор кластера

```yaml
spec:
  clusterRef:
    name: db1
    namespaceFrom: OperatorNamespace
```

`namespaceFrom` по умолчанию `OperatorNamespace`. Оператор читает кластер только из namespace оператора и применяет `MongoTenant` (имена, роли, квоты).

`namespaceFrom: SameNamespace` — для базы, которая уже стоит в namespace приложения, и admin Secret лежит рядом. `MongoCluster` создаётся в том же namespace. База и пользователь указывают его через `SameNamespace`. `MongoTenant` не нужен. Если такого имени в этом namespace нет, оператор не ищет его в namespace оператора. `SameNamespace` не открывает кластер оператора, а `OperatorNamespace` не открывает кластер в namespace приложения.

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

`MongoTenant`, созданный вне namespace оператора, ничего не разрешает.

## MongoDatabase

`spec.name` immutable, не длиннее 64 байт, и совпадает с `^[A-Za-z_][A-Za-z0-9_-]*$`. Имена `admin`, `local` и `config` отклоняются. Если `listDatabases` на primary не содержит имя, оператор создаёт marker-коллекцию `_mongo_provisioning`. `dropDatabase` не вызывается. Удаление объекта базу не трогает.

## MongoUser

Пользователи создаются в `admin`. `authSource` в Secret — `admin`. Механизм по умолчанию `SCRAM-SHA-256`, либо `SCRAM-SHA-1`.

Роли — database-scoped built-ins: `read`, `readWrite`, `dbAdmin`, `dbOwner`, `userAdmin`. Cluster-роли вроде `root` отклоняются.

`username` immutable. Без `usernameSuffix` имя учётки — `spec.username`, пароль после `createUser` не меняется. С `usernameSuffix` оператор дописывает случайные символы `a-z0-9` (по умолчанию 4). Паттерны тенанта сверяются с префиксом. Полное имя — `status.username`.

### Ротация пароля

Ротация начинается при увеличении `password.generation` или по `password.rotateEvery`. Оператор создаёт второго пользователя с новым suffix и теми же ролями, затем переключает Secret. Предыдущий пользователь живёт до `retention` (по умолчанию `24h`, минимум `5m`). Одновременно не больше двух учёток. Finalizer удаляет обе сразу.

### Шаблон Secret

Поддерживаемые поля шаблона (доступен Sprig, кроме `env`, `expandenv` и `getHostByName`):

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
| `.PreviousURI` | URI предыдущей учётки |
| `.PreviousTLS_URI` | TLS URI предыдущей учётки |
| `.Primary` | Выбранный writable member (`Name`, `Host`, `Port`, `Index`, `Attributes`) |
| `.Members` | Все member из spec кластера (те же поля) |
| `.Item` | Текущий member внутри `forEach: members` |
| `.Primary.Attributes.*` / `.Members[].Attributes.*` / `.Item.Attributes.*` | Атрибуты member из `MongoCluster.spec.members[].attributes` |

Оператор сам пишет ключи `USERNAME`, `PASSWORD`, `URI`, `TLS_URI` (и `*_PREVIOUS` при retention). Secret помечается `app.kubernetes.io/managed-by=mongo-provisioning-operator` и принадлежит `MongoUser`. Удаление `MongoUser` дропает учётки и удаляет Secret.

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
