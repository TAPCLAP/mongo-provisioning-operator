package mongo

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/bson"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

type usersInfoResult struct {
	Users []struct {
		User  string `bson:"user"`
		Roles []struct {
			Role string `bson:"role"`
			DB   string `bson:"db"`
		} `bson:"roles"`
	} `bson:"users"`
}

// CreateUser creates an account in admin. An existing account is left in place.
func (c *driverClient) CreateUser(ctx context.Context, account Account) error {
	exists, _, err := c.UserRoles(ctx, account.Name)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	mechanism := account.Mechanism
	if mechanism == "" {
		mechanism = mongov1alpha1.AuthSCRAMSHA256
	}
	return c.run(ctx, bson.D{
		{Key: "createUser", Value: account.Name},
		{Key: "pwd", Value: account.Password},
		{Key: "mechanisms", Value: bson.A{string(mechanism)}},
		{Key: "roles", Value: roleDocuments(account.Roles)},
		{Key: writeConcernKey, Value: bson.D{{Key: "w", Value: c.writeConcern()}}},
	}, nil)
}

// UpdateRoles replaces the account roles. The password is not changed.
func (c *driverClient) UpdateRoles(ctx context.Context, name string, roles []mongov1alpha1.RoleSpec) error {
	return c.run(ctx, bson.D{
		{Key: "updateUser", Value: name},
		{Key: "roles", Value: roleDocuments(roles)},
		{Key: writeConcernKey, Value: bson.D{{Key: "w", Value: c.writeConcern()}}},
	}, nil)
}

// UserRoles reads the roles of one admin user.
func (c *driverClient) UserRoles(ctx context.Context, name string) (bool, []mongov1alpha1.RoleSpec, error) {
	var result usersInfoResult
	err := c.run(ctx, bson.D{{Key: "usersInfo", Value: name}}, &result)
	if err != nil {
		return false, nil, err
	}
	if len(result.Users) == 0 {
		return false, nil, nil
	}
	roles := make([]mongov1alpha1.RoleSpec, 0, len(result.Users[0].Roles))
	for _, role := range result.Users[0].Roles {
		roles = append(roles, mongov1alpha1.RoleSpec{Database: role.DB, Role: mongov1alpha1.BuiltInRole(role.Role)})
	}
	return true, roles, nil
}

// DropUser removes an admin account. A missing account is not an error.
func (c *driverClient) DropUser(ctx context.Context, name string) error {
	err := c.run(ctx, bson.D{
		{Key: "dropUser", Value: name},
		{Key: writeConcernKey, Value: bson.D{{Key: "w", Value: c.writeConcern()}}},
	}, nil)
	if err != nil {
		if code, ok := commandErrorCode(err); ok && code == 11 {
			return nil
		}
		return err
	}
	return nil
}

// SameRoles reports whether two role lists grant the same database roles.
func SameRoles(left, right []mongov1alpha1.RoleSpec) bool {
	if len(left) != len(right) {
		return false
	}
	want := append([]mongov1alpha1.RoleSpec(nil), left...)
	got := append([]mongov1alpha1.RoleSpec(nil), right...)
	slices.SortFunc(want, compareRoles)
	slices.SortFunc(got, compareRoles)
	return slices.Equal(want, got)
}

func compareRoles(a, b mongov1alpha1.RoleSpec) int {
	if a.Database != b.Database {
		if a.Database < b.Database {
			return -1
		}
		return 1
	}
	if a.Role == b.Role {
		return 0
	}
	if a.Role < b.Role {
		return -1
	}
	return 1
}

func roleDocuments(roles []mongov1alpha1.RoleSpec) bson.A {
	docs := make(bson.A, 0, len(roles))
	for _, role := range roles {
		docs = append(docs, bson.D{{Key: "role", Value: string(role.Role)}, {Key: "db", Value: role.Database}})
	}
	return docs
}
