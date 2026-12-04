package mongo

import (
	"context"

	"go.mongodb.org/mongo-driver/bson"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

type listDatabasesResult struct {
	Databases []struct {
		Name string `bson:"name"`
	} `bson:"databases"`
}

// EnsureDatabase creates the database when it is missing.
// An existing database is left unchanged, including its collections.
func (c *driverClient) EnsureDatabase(ctx context.Context, name string) error {
	names, err := c.ListDatabases(ctx)
	if err != nil {
		return err
	}
	for _, existing := range names {
		if existing == name {
			return nil
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	err = c.client.Database(name).RunCommand(runCtx, bson.D{
		{Key: "create", Value: mongov1alpha1.MarkerCollection},
		{Key: "writeConcern", Value: bson.D{{Key: "w", Value: c.writeConcern()}}},
	}).Err()
	if err != nil {
		if code, ok := commandErrorCode(err); ok && code == 48 {
			return nil
		}
		return err
	}
	return nil
}

// ListDatabases returns database names from the primary.
func (c *driverClient) ListDatabases(ctx context.Context) ([]string, error) {
	var result listDatabasesResult
	if err := c.run(ctx, bson.D{{Key: "listDatabases", Value: 1}, {Key: "nameOnly", Value: true}}, &result); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(result.Databases))
	for _, database := range result.Databases {
		names = append(names, database.Name)
	}
	return names, nil
}
