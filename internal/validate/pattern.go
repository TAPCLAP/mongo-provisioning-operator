package validate

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

const maxPatternLength = 256

var (
	namePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
	builtInRoles = map[mongov1alpha1.BuiltInRole]struct{}{
		mongov1alpha1.RoleRead:      {},
		mongov1alpha1.RoleReadWrite: {},
		mongov1alpha1.RoleDBAdmin:   {},
		mongov1alpha1.RoleDBOwner:   {},
		mongov1alpha1.RoleUserAdmin: {},
	}
	systemDatabases = map[string]struct{}{
		"admin":  {},
		"local":  {},
		"config": {},
	}
)

// DatabaseDenied reports a database the operator will not create or grant.
func DatabaseDenied(name string) bool {
	_, ok := systemDatabases[strings.ToLower(name)]
	return ok
}

// RoleAllowed reports whether role is one of the database-scoped built-in roles.
func RoleAllowed(role mongov1alpha1.BuiltInRole) bool {
	_, ok := builtInRoles[role]
	return ok
}

// ValidName reports whether name matches the operator identifier rules.
func ValidName(name string, maxLen int) bool {
	return name != "" && len(name) <= maxLen && namePattern.MatchString(name)
}

// Match reports whether name matches the pattern rule.
func Match(rule mongov1alpha1.PatternRule, name string) (bool, error) {
	for _, pattern := range rule.Patterns {
		if len(pattern) > maxPatternLength {
			return false, fmt.Errorf("pattern exceeds %d characters", maxPatternLength)
		}
		switch rule.NormalizedType() {
		case mongov1alpha1.PatternRegex:
			re, err := regexp.Compile(`\A(?:` + pattern + `)\z`)
			if err != nil {
				return false, fmt.Errorf("compile regex %q: %w", pattern, err)
			}
			if re.MatchString(name) {
				return true, nil
			}
		default:
			ok, err := filepath.Match(pattern, name)
			if err != nil {
				return false, fmt.Errorf("compile glob %q: %w", pattern, err)
			}
			if ok {
				return true, nil
			}
		}
	}
	return false, nil
}

// ParseRetention returns the retention window, applying the default and the 5m floor.
func ParseRetention(raw string) (time.Duration, error) {
	if raw == "" {
		raw = mongov1alpha1.DefaultPasswordRetention
	}
	duration, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse retention: %w", err)
	}
	minRetention, err := time.ParseDuration(mongov1alpha1.MinPasswordRetention)
	if err != nil {
		return 0, err
	}
	if duration < minRetention {
		return 0, fmt.Errorf("retention must be at least %s", mongov1alpha1.MinPasswordRetention)
	}
	return duration, nil
}

// ParseRotateEvery returns the schedule interval. Empty means manual rotation only.
func ParseRotateEvery(raw string, retention time.Duration) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}
	every, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse rotateEvery: %w", err)
	}
	if every <= retention {
		return 0, fmt.Errorf("rotateEvery must be longer than retention")
	}
	return every, nil
}

// UsernameSuffixLength returns how many random characters to append.
// Zero means the account name is spec.username.
func UsernameSuffixLength(suffix *mongov1alpha1.UsernameSuffix) (int, error) {
	if suffix == nil {
		return 0, nil
	}
	n := int(suffix.Length)
	if n == 0 {
		return mongov1alpha1.DefaultUsernameSuffixLength, nil
	}
	if n < 1 || n > 60 {
		return 0, fmt.Errorf("usernameSuffix.length must be from 1 to 60")
	}
	return n, nil
}
