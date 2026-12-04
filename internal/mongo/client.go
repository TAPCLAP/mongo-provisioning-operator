package mongo

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	mdriver "go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

const (
	commandTimeout  = 15 * time.Second
	writeConcernKey = "writeConcern"
)

// Session is the admin connection material for one cluster.
type Session struct {
	User       string
	Password   string
	TLS        *mongov1alpha1.ClusterTLS
	CA         []byte
	ClientCert []byte
	ClientKey  []byte
	// Majority uses write concern majority. Standalone uses w:1.
	Majority bool
}

// Account is a user in the admin database.
type Account struct {
	Name      string
	Password  string
	Mechanism mongov1alpha1.AuthMechanism
	Roles     []mongov1alpha1.RoleSpec
}

// Client talks to one mongod member.
type Client interface {
	Probe(ctx context.Context) (Probe, error)
	EnsureDatabase(ctx context.Context, name string) error
	ListDatabases(ctx context.Context) ([]string, error)
	CreateUser(ctx context.Context, account Account) error
	UpdateRoles(ctx context.Context, name string, roles []mongov1alpha1.RoleSpec) error
	UserRoles(ctx context.Context, name string) (bool, []mongov1alpha1.RoleSpec, error)
	DropUser(ctx context.Context, name string) error
	Close(ctx context.Context) error
}

// Opener dials one member.
type Opener interface {
	Open(ctx context.Context, member mongov1alpha1.MongoMember, session Session) (Client, error)
}

// Dialer opens a direct connection with the official MongoDB driver.
type Dialer struct{}

// Open connects to one member and pings it.
func (Dialer) Open(ctx context.Context, member mongov1alpha1.MongoMember, session Session) (Client, error) {
	tlsConfig, err := clientTLS(member, session)
	if err != nil {
		return nil, err
	}
	opts := options.Client().
		SetHosts([]string{fmt.Sprintf("%s:%d", member.Host, member.AddressPort())}).
		SetDirect(true).
		SetConnectTimeout(commandTimeout).
		SetServerSelectionTimeout(commandTimeout).
		SetAuth(options.Credential{
			AuthSource: mongov1alpha1.AuthDatabase,
			Username:   session.User,
			Password:   session.Password,
		})
	if tlsConfig != nil {
		opts.SetTLSConfig(tlsConfig)
	}
	dialCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	client, err := mdriver.Connect(dialCtx, opts)
	if err != nil {
		return nil, err
	}
	if err := client.Ping(dialCtx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, err
	}
	return &driverClient{client: client, majority: session.Majority}, nil
}

type driverClient struct {
	client   *mdriver.Client
	majority bool
}

func (c *driverClient) Close(ctx context.Context) error {
	return c.client.Disconnect(ctx)
}

func (c *driverClient) admin() *mdriver.Database {
	return c.client.Database(mongov1alpha1.AuthDatabase)
}

func (c *driverClient) run(ctx context.Context, cmd bson.D, out any) error {
	runCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	result := c.admin().RunCommand(runCtx, cmd)
	if out == nil {
		return result.Err()
	}
	return result.Decode(out)
}

func (c *driverClient) writeConcern() any {
	if c.majority {
		return "majority"
	}
	return int32(1)
}

func clientTLS(member mongov1alpha1.MongoMember, session Session) (*tls.Config, error) {
	if session.TLS == nil || !session.TLS.Enabled() {
		return nil, nil
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if session.TLS.Mode == mongov1alpha1.TLSModeSkipVerify {
		cfg.InsecureSkipVerify = true
	}
	serverName := session.TLS.ServerName
	if serverName == "" {
		serverName = member.Host
	}
	cfg.ServerName = serverName
	if len(session.CA) > 0 {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(session.CA) {
			return nil, fmt.Errorf("tls ca bundle is not valid PEM")
		}
		cfg.RootCAs = pool
	}
	if len(session.ClientCert) > 0 || len(session.ClientKey) > 0 {
		cert, err := tls.X509KeyPair(session.ClientCert, session.ClientKey)
		if err != nil {
			return nil, fmt.Errorf("tls client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
}

func commandErrorCode(err error) (int32, bool) {
	if cmd, ok := errors.AsType[mdriver.CommandError](err); ok {
		return cmd.Code, true
	}
	return 0, false
}
