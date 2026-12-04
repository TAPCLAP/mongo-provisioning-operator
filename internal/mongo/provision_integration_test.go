//go:build integration

package mongo_test

import (
	"context"
	"testing"
	"time"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/mongo"
	"github.com/tapclap/mongo-provisioning-operator/internal/mongotest"
)

func TestStandaloneProvision(t *testing.T) {
	ctx := context.Background()
	server := mongotest.StartStandalone(t, ctx)
	client := server.Open(t, ctx, server.Admin)
	defer client.Close(ctx)

	if err := client.EnsureDatabase(ctx, "payments_app"); err != nil {
		t.Fatal(err)
	}
	names, err := client.ListDatabases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(names, "payments_app") {
		t.Fatalf("databases = %v", names)
	}
	account := mongo.Account{
		Name: "payments_app", Password: "s3cret", Mechanism: mongov1alpha1.AuthSCRAMSHA256,
		Roles: []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleRead}},
	}
	if err := client.CreateUser(ctx, account); err != nil {
		t.Fatal(err)
	}
	if err := client.CreateUser(ctx, account); err != nil {
		t.Fatal(err)
	}
	exists, roles, err := client.UserRoles(ctx, account.Name)
	if err != nil || !exists || !mongo.SameRoles(roles, account.Roles) {
		t.Fatalf("roles = %v exists=%v err=%v", roles, exists, err)
	}
	updated := []mongov1alpha1.RoleSpec{{Database: "payments_app", Role: mongov1alpha1.RoleReadWrite}}
	if err := client.UpdateRoles(ctx, account.Name, updated); err != nil {
		t.Fatal(err)
	}
	_, roles, err = client.UserRoles(ctx, account.Name)
	if err != nil || !mongo.SameRoles(roles, updated) {
		t.Fatalf("updated roles = %v err=%v", roles, err)
	}
	if err := client.DropUser(ctx, account.Name); err != nil {
		t.Fatal(err)
	}
	if err := client.DropUser(ctx, account.Name); err != nil {
		t.Fatal(err)
	}
	exists, _, err = client.UserRoles(ctx, account.Name)
	if err != nil || exists {
		t.Fatalf("user still exists=%v err=%v", exists, err)
	}
	names, err = client.ListDatabases(ctx)
	if err != nil || !contains(names, "payments_app") {
		t.Fatalf("database was dropped: %v err=%v", names, err)
	}
}

func TestReplicaSetProvision(t *testing.T) {
	ctx := context.Background()
	server := mongotest.StartReplicaSet(t, ctx)
	client := server.Open(t, ctx, server.Admin)
	defer client.Close(ctx)
	probe, err := client.Probe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !probe.WritablePrimary || probe.SetName != "rs0" || probe.Mongos {
		t.Fatalf("probe = %+v", probe)
	}
	if err := client.EnsureDatabase(ctx, "payments_rs"); err != nil {
		t.Fatal(err)
	}
	account := mongo.Account{
		Name: "payments_rs", Password: "s3cret", Mechanism: mongov1alpha1.AuthSCRAMSHA256,
		Roles: []mongov1alpha1.RoleSpec{{Database: "payments_rs", Role: mongov1alpha1.RoleReadWrite}},
	}
	if err := client.CreateUser(ctx, account); err != nil {
		t.Fatal(err)
	}
	exists, roles, err := client.UserRoles(ctx, account.Name)
	if err != nil || !exists || !mongo.SameRoles(roles, account.Roles) {
		t.Fatalf("roles = %v exists=%v err=%v", roles, exists, err)
	}
	if err := client.DropUser(ctx, account.Name); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		exists, _, err = client.UserRoles(ctx, account.Name)
		if err == nil && !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("user still exists=%v err=%v", exists, err)
		}
		time.Sleep(time.Second)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
