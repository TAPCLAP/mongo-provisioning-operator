package password

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"
)

const (
	// DefaultRetention is the window used when spec omits retention.
	DefaultRetention = 24 * time.Hour
	// MinRetention is the shortest window the API accepts.
	MinRetention = 5 * time.Minute
)

// Input is the rotation state the planner can see. It never logs passwords.
type Input struct {
	Now              time.Time
	Suffix           bool
	SpecGeneration   int32
	StatusGeneration int32
	Retention        time.Duration
	RotateEvery      time.Duration
	RotatedAt        time.Time
	RetainedUntil    time.Time
	SecretPassword   string
	SecretPrevious   string
	AppliedHash      string
	StatusUsername   string
	PendingUsername  string
}

// Output tells the controller which account to create and which Secret to publish.
type Output struct {
	Create           bool
	Rotate           bool
	DropPrevious     bool
	SecretMissing    bool
	SecretDrift      bool
	ClearPending     bool
	WriteSecret      bool
	Password         string
	PreviousPassword string
	Hash             string
	Generation       int32
	RotatedAt        time.Time
	RetainedUntil    time.Time
}

// Plan decides whether to create, finish, rotate, or drop an account.
// A rotation never changes the password of an existing account.
func Plan(in Input) (Output, error) {
	retention := in.Retention
	if retention == 0 {
		retention = DefaultRetention
	}
	out := Output{
		Password:         in.SecretPassword,
		PreviousPassword: in.SecretPrevious,
		Generation:       in.StatusGeneration,
		RotatedAt:        in.RotatedAt,
		RetainedUntil:    in.RetainedUntil,
		Hash:             in.AppliedHash,
	}
	if in.PendingUsername != "" && in.PendingUsername != in.StatusUsername {
		if in.SecretPassword == "" {
			out.SecretMissing = true
			return out, nil
		}
		out.Create = true
		out.WriteSecret = true
		out.Password = in.SecretPassword
		out.PreviousPassword = in.SecretPrevious
		out.Hash = Hash(in.SecretPassword)
		out.Generation = in.SpecGeneration
		out.RotatedAt = in.Now
		if out.RetainedUntil.IsZero() {
			out.RetainedUntil = in.Now.Add(retention)
		}
		return out, nil
	}
	if in.PendingUsername != "" && in.PendingUsername == in.StatusUsername {
		out.ClearPending = true
		out.WriteSecret = true
	}

	windowOpen := !in.RetainedUntil.IsZero() && in.Now.Before(in.RetainedUntil)
	if !in.RetainedUntil.IsZero() && !in.Now.Before(in.RetainedUntil) {
		out.DropPrevious = true
		out.RetainedUntil = time.Time{}
		out.PreviousPassword = ""
		out.WriteSecret = true
		windowOpen = false
	}

	if in.AppliedHash == "" {
		if in.SecretPassword == "" {
			generated, err := Generate()
			if err != nil {
				return Output{}, err
			}
			out.Password = generated
		}
		out.Create = true
		out.WriteSecret = true
		out.Hash = Hash(out.Password)
		out.RotatedAt = in.Now
		out.Generation = in.SpecGeneration
		out.PreviousPassword = ""
		out.RetainedUntil = time.Time{}
		out.DropPrevious = false
		return out, nil
	}

	if in.SecretPassword == "" {
		out.SecretMissing = true
		return out, nil
	}
	secretHash := Hash(in.SecretPassword)
	scheduleDue := in.Suffix && in.RotateEvery > 0 && !in.RotatedAt.IsZero() && !in.Now.Before(in.RotatedAt.Add(in.RotateEvery))
	generationDue := in.Suffix && in.SpecGeneration > in.StatusGeneration
	if !scheduleDue && !generationDue {
		if secretHash != in.AppliedHash {
			out.SecretDrift = true
		}
		return out, nil
	}

	out.Rotate = true
	out.Create = true
	out.WriteSecret = true
	out.DropPrevious = windowOpen || out.DropPrevious
	if secretHash == in.AppliedHash {
		out.PreviousPassword = in.SecretPassword
	} else {
		out.PreviousPassword = ""
	}
	generated, err := Generate()
	if err != nil {
		return Output{}, err
	}
	out.Password = generated
	out.Hash = Hash(generated)
	out.RotatedAt = in.Now
	out.RetainedUntil = in.Now.Add(retention)
	out.Generation = in.SpecGeneration
	return out, nil
}

// Generate returns a URL-safe password from crypto/rand.
func Generate() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Hash is the SHA-256 hex digest stored in status. It is not a SCRAM verifier.
func Hash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}
