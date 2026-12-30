package mongo

import (
	"net/url"
	"strings"
	"testing"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestBuildURI(t *testing.T) {
	members := []mongov1alpha1.MongoMember{
		{Name: "a", Host: "a.internal", Port: 27017},
		{Name: "arb", Host: "arb.internal", Port: 27017},
		{Name: "b", Host: "b.internal", Port: 27018},
	}
	uri := BuildURI("payments_app", "p@ss/word", members, map[string]bool{"arb": true}, "rs0", mongov1alpha1.AuthSCRAMSHA256, "", nil, false)
	if strings.Contains(uri, "arb.internal") {
		t.Fatalf("arbiter leaked into %s", uri)
	}
	if !strings.Contains(uri, "a.internal:27017,b.internal:27018") {
		t.Fatalf("hosts = %s", uri)
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.User.Username() != "payments_app" {
		t.Fatalf("user = %s", parsed.User.Username())
	}
	password, _ := parsed.User.Password()
	if password != "p@ss/word" {
		t.Fatalf("password = %q", password)
	}
	if parsed.Path != "/" {
		t.Fatalf("empty dbName path = %q", parsed.Path)
	}
	query := parsed.Query()
	if query.Get("replicaSet") != "rs0" || query.Get("authSource") != "admin" || query.Get("authMechanism") != "SCRAM-SHA-256" {
		t.Fatalf("query = %v", query)
	}
	if query.Get("tls") != "" {
		t.Fatalf("plain URI has tls: %v", query)
	}

	standalone := BuildURI("u", "p", members[:1], nil, "", "", "", nil, false)
	parsed, err = url.Parse(standalone)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("replicaSet") != "" || parsed.Query().Get("authMechanism") != "SCRAM-SHA-256" {
		t.Fatalf("standalone query = %v", parsed.Query())
	}
}

func TestBuildURIDatabasePath(t *testing.T) {
	members := []mongov1alpha1.MongoMember{{Name: "a", Host: "a.internal", Port: 27017}}

	withDB := BuildURI("u", "p", members, nil, "", mongov1alpha1.AuthSCRAMSHA256, "payments_app", nil, false)
	parsed, err := url.Parse(withDB)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/payments_app" {
		t.Fatalf("dbName path = %q", parsed.Path)
	}
	if parsed.Query().Get("authSource") != "admin" {
		t.Fatalf("authSource changed with dbName: %v", parsed.Query())
	}

	escaped := BuildURI("u", "p", members, nil, "", mongov1alpha1.AuthSCRAMSHA256, "db name", nil, false)
	if !strings.Contains(escaped, "/db%20name?") {
		t.Fatalf("expected path-escaped dbName in %s", escaped)
	}
}

func TestBuildURITLS(t *testing.T) {
	members := []mongov1alpha1.MongoMember{{Name: "a", Host: "a.internal", Port: 27017}}

	tlsURI := BuildURI("u", "p", members, nil, "", mongov1alpha1.AuthSCRAMSHA256, "", nil, true)
	parsed, err := url.Parse(tlsURI)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("tls") != "true" || parsed.Query().Get("tlsCAFile") != mongov1alpha1.DefaultCAFile {
		t.Fatalf("default tls query = %v", parsed.Query())
	}
	if parsed.Query().Get("ssl") != "" {
		t.Fatalf("ssl alias present: %v", parsed.Query())
	}

	insecure := true
	allow := true
	tlsURI = BuildURI("u", "p", members, nil, "", mongov1alpha1.AuthSCRAMSHA256, "", &mongov1alpha1.SecretTLS{
		Insecure:                 &insecure,
		AllowInvalidCertificates: &allow,
		CertificateKeyFile:       "/certs/client.pem",
	}, true)
	parsed, err = url.Parse(tlsURI)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("tlsInsecure") != "true" || query.Get("tlsCertificateKeyFile") != "/certs/client.pem" {
		t.Fatalf("insecure query = %v", query)
	}
	if query.Get("tlsAllowInvalidCertificates") != "" || query.Get("tlsAllowInvalidHostnames") != "" {
		t.Fatalf("insecure also set allowInvalid: %v", query)
	}

	hostnames := true
	tlsURI = BuildURI("u", "p", members, nil, "", mongov1alpha1.AuthSCRAMSHA256, "app_db", &mongov1alpha1.SecretTLS{
		CAFile:                   "/etc/ssl/custom.crt",
		AllowInvalidCertificates: &allow,
		AllowInvalidHostnames:    &hostnames,
	}, true)
	query = mustQuery(t, tlsURI)
	if query.Get("tlsCAFile") != "/etc/ssl/custom.crt" || query.Get("tlsAllowInvalidCertificates") != "true" || query.Get("tlsAllowInvalidHostnames") != "true" {
		t.Fatalf("allowInvalid query = %v", query)
	}
	if query.Get("tlsInsecure") != "" {
		t.Fatalf("allowInvalid set tlsInsecure: %v", query)
	}
	parsed, err = url.Parse(tlsURI)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/app_db" {
		t.Fatalf("tls URI dbName path = %q", parsed.Path)
	}
}

func TestBuildURIWithoutCredentials(t *testing.T) {
	members := []mongov1alpha1.MongoMember{{Name: "a", Host: "a.internal", Port: 27017}}

	for _, withTLS := range []bool{false, true} {
		raw := BuildURI("", "", members, nil, "rs0", mongov1alpha1.AuthSCRAMSHA256, "app_db", nil, withTLS)
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if parsed.User != nil || strings.Contains(raw, "@") {
			t.Fatalf("credentials in %s", raw)
		}
		query := parsed.Query()
		if query.Has("authMechanism") {
			t.Fatalf("authMechanism without a user: %v", query)
		}
		if query.Get("authSource") != "admin" || query.Get("replicaSet") != "rs0" || parsed.Path != "/app_db" {
			t.Fatalf("uri = %s", raw)
		}
		if query.Has("tls") != withTLS {
			t.Fatalf("withTLS=%t query = %v", withTLS, query)
		}
		// The driver must accept the string as it is.
		if err := options.Client().ApplyURI(raw).Validate(); err != nil && !withTLS {
			t.Fatalf("driver rejected %s: %v", raw, err)
		}
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Query()
}
