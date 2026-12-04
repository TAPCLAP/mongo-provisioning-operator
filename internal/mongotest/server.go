//go:build integration

package mongotest

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/mongo"
)

const (
	// Image is the official MongoDB image used by integration tests.
	Image = "mongo:8.0"
	// AdminUser is the root account created in the container.
	AdminUser = "root"
	// AdminPassword is the root password created in the container.
	AdminPassword = "secret"
)

// Server is one MongoDB container the operator can dial.
type Server struct {
	Member      mongov1alpha1.MongoMember
	ReplicaSet  string
	Admin       mongo.Session
	container   testcontainers.Container
}

// StartStandalone runs mongo:8.0 with root auth.
func StartStandalone(t *testing.T, ctx context.Context) *Server {
	t.Helper()
	container := start(t, ctx, testcontainers.ContainerRequest{
		Image:        Image,
		ExposedPorts: []string{"27017/tcp"},
		Env: map[string]string{
			"MONGO_INITDB_ROOT_USERNAME": AdminUser,
			"MONGO_INITDB_ROOT_PASSWORD": AdminPassword,
		},
		WaitingFor: wait.ForLog("Waiting for connections").WithOccurrence(2).WithStartupTimeout(3 * time.Minute),
	})
	return ready(t, ctx, container, "", AdminUser, AdminPassword)
}

// StartReplicaSet runs a one-member replica set with auth.
func StartReplicaSet(t *testing.T, ctx context.Context) *Server {
	t.Helper()
	container := start(t, ctx, testcontainers.ContainerRequest{
		Image:        Image,
		ExposedPorts: []string{"27017/tcp"},
		Entrypoint:   []string{"bash", "-c"},
		Cmd: []string{`
set -eu
umask 077
printf '%s\n' 'MDEyMzQ1Njc4OWFiY2RlZg==' > /data/db/keyfile
chmod 400 /data/db/keyfile
chown mongodb:mongodb /data/db/keyfile
exec docker-entrypoint.sh mongod --replSet rs0 --bind_ip_all --auth --keyFile /data/db/keyfile
`},
		WaitingFor: wait.ForLog("Waiting for connections").WithStartupTimeout(3 * time.Minute),
	})
	if err := execMongo(ctx, container, `try { rs.status().ok } catch (e) { rs.initiate({_id:"rs0", members:[{_id:0, host:"127.0.0.1:27017"}]}) }`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		err := execMongo(ctx, container, `const hello = db.adminCommand({hello:1}); if (!hello.isWritablePrimary) { quit(1) }`)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("replica set did not elect a primary: %v", err)
		}
		time.Sleep(2 * time.Second)
	}
	if err := execMongo(ctx, container, `db.getSiblingDB("admin").createUser({user:"root", pwd:"secret", roles:[{role:"root", db:"admin"}]})`); err != nil {
		t.Fatal(err)
	}
	return ready(t, ctx, container, "rs0", AdminUser, AdminPassword)
}

// Open dials the member with the given session, retrying while MongoDB starts.
func (s *Server) Open(t *testing.T, ctx context.Context, session mongo.Session) mongo.Client {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	var last error
	for {
		client, err := (mongo.Dialer{}).Open(ctx, s.Member, session)
		if err == nil {
			return client
		}
		last = err
		if time.Now().After(deadline) {
			t.Fatalf("dial: %v", last)
		}
		time.Sleep(2 * time.Second)
	}
}

// TryOpen dials once and returns the error to the caller.
func (s *Server) TryOpen(ctx context.Context, session mongo.Session) (mongo.Client, error) {
	return (mongo.Dialer{}).Open(ctx, s.Member, session)
}

func start(t *testing.T, ctx context.Context, request testcontainers.ContainerRequest) testcontainers.Container {
	t.Helper()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: request,
	})
	if err != nil {
		t.Fatalf("create mongo container: %v", err)
	}
	t.Cleanup(func() {
		_ = container.Terminate(context.Background())
	})
	if err := container.Start(ctx); err != nil {
		logs, logErr := container.Logs(ctx)
		body, _ := io.ReadAll(logs)
		t.Fatalf("start mongo: %v\nlogs (%v): %s", err, logErr, body)
	}
	return container
}

func ready(t *testing.T, ctx context.Context, container testcontainers.Container, replicaSet, user, password string) *Server {
	t.Helper()
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// When tests run inside Docker with a mounted docker.sock, Host() may return
	// localhost which is unreachable from the test container. Prefer the gateway.
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		if gateway, err := container.ContainerIP(ctx); err == nil && gateway != "" {
			host = gateway
		}
	}
	mapped, err := container.MappedPort(ctx, "27017/tcp")
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(mapped.Port())
	if err != nil {
		t.Fatal(err)
	}
	// Prefer the container IP on the docker network when reachable (DinD / sibling containers).
	if ip, err := container.ContainerIP(ctx); err == nil && ip != "" {
		if tryDial(ctx, ip, 27017, user, password, replicaSet != "") {
			host = ip
			port = 27017
		}
	}
	server := &Server{
		Member:     mongov1alpha1.MongoMember{Name: "only", Host: host, Port: int32(port)},
		ReplicaSet: replicaSet,
		Admin: mongo.Session{
			User:     user,
			Password: password,
			Majority: replicaSet != "",
		},
		container: container,
	}
	client := server.Open(t, ctx, server.Admin)
	_ = client.Close(ctx)
	return server
}

func tryDial(ctx context.Context, host string, port int, user, password string, majority bool) bool {
	member := mongov1alpha1.MongoMember{Name: "probe", Host: host, Port: int32(port)}
	client, err := (mongo.Dialer{}).Open(ctx, member, mongo.Session{User: user, Password: password, Majority: majority})
	if err != nil {
		return false
	}
	_ = client.Close(ctx)
	return true
}

func execMongo(ctx context.Context, container testcontainers.Container, script string) error {
	code, reader, err := container.Exec(ctx, []string{"mongosh", "--quiet", "--host", "127.0.0.1", "--port", "27017", "--eval", script})
	if err != nil {
		return err
	}
	output, _ := io.ReadAll(reader)
	if code != 0 {
		return fmt.Errorf("mongosh exit %d: %s", code, output)
	}
	return nil
}
