package mongo

import (
	"net"
	"net/url"
	"strconv"
	"strings"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

// BuildURI returns a mongodb:// URI for the application.
// Arbiters are omitted. User and password are percent-encoded.
// An empty user omits the credentials and authMechanism: drivers reject a SCRAM
// mechanism without a username. authSource stays for credentials passed separately.
// dbName is the URI path (default database); empty keeps an empty path.
// withTLS adds tls=true and the parameters selected by tlsSpec.
func BuildURI(user, password string, members []mongov1alpha1.MongoMember, arbiters map[string]bool, replicaSet string, mechanism mongov1alpha1.AuthMechanism, dbName string, tlsSpec *mongov1alpha1.SecretTLS, withTLS bool) string {
	if mechanism == "" {
		mechanism = mongov1alpha1.AuthSCRAMSHA256
	}
	hosts := make([]string, 0, len(members))
	for _, member := range members {
		if arbiters[member.Name] {
			continue
		}
		hosts = append(hosts, net.JoinHostPort(member.Host, strconv.Itoa(int(member.AddressPort()))))
	}
	query := url.Values{}
	query.Set("authSource", mongov1alpha1.AuthDatabase)
	if user != "" {
		query.Set("authMechanism", string(mechanism))
	}
	if replicaSet != "" {
		query.Set("replicaSet", replicaSet)
	}
	if withTLS {
		query.Set("tls", "true")
		query.Set("tlsCAFile", tlsSpec.CAFileOrDefault())
		if tlsSpec != nil && tlsSpec.CertificateKeyFile != "" {
			query.Set("tlsCertificateKeyFile", tlsSpec.CertificateKeyFile)
		}
		if tlsSpec != nil && boolValue(tlsSpec.Insecure) {
			query.Set("tlsInsecure", "true")
		} else if tlsSpec != nil {
			if boolValue(tlsSpec.AllowInvalidCertificates) {
				query.Set("tlsAllowInvalidCertificates", "true")
			}
			if boolValue(tlsSpec.AllowInvalidHostnames) {
				query.Set("tlsAllowInvalidHostnames", "true")
			}
		}
	}
	var b strings.Builder
	b.WriteString("mongodb://")
	if user != "" {
		b.WriteString(url.UserPassword(user, password).String())
		b.WriteByte('@')
	}
	b.WriteString(strings.Join(hosts, ","))
	b.WriteByte('/')
	if dbName != "" {
		b.WriteString(url.PathEscape(dbName))
	}
	b.WriteByte('?')
	b.WriteString(query.Encode())
	return b.String()
}

// Arbiters returns member names whose last probe reported arbiterOnly.
func Arbiters(members []mongov1alpha1.MemberStatus) map[string]bool {
	out := map[string]bool{}
	for _, member := range members {
		if member.Arbiter {
			out[member.Name] = true
		}
	}
	return out
}

func boolValue(v *bool) bool {
	return v != nil && *v
}
