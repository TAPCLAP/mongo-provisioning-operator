package controller

import (
	"crypto/rand"
	"fmt"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
	"github.com/tapclap/mongo-provisioning-operator/internal/validate"
)

const usernameAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func accountPrefix(user *mongov1alpha1.MongoUser) string {
	return user.Spec.Username
}

func suffixLength(user *mongov1alpha1.MongoUser) (int, error) {
	return validate.UsernameSuffixLength(user.Spec.UsernameSuffix)
}

func nextAccountName(prefix string, n int, avoid ...string) (string, error) {
	denied := map[string]struct{}{}
	for _, name := range avoid {
		if name != "" {
			denied[name] = struct{}{}
		}
	}
	if n == 0 {
		return prefix, nil
	}
	for range 8 {
		suffix, err := randomSuffix(n)
		if err != nil {
			return "", err
		}
		name := prefix + suffix
		if _, ok := denied[name]; ok {
			continue
		}
		return name, nil
	}
	return "", fmt.Errorf("could not choose a username suffix")
}

func randomSuffix(n int) (string, error) {
	const limit = 252
	out := make([]byte, n)
	buf := make([]byte, 1)
	for i := 0; i < n; {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		if int(buf[0]) >= limit {
			continue
		}
		out[i] = usernameAlphabet[int(buf[0])%len(usernameAlphabet)]
		i++
	}
	return string(out), nil
}
