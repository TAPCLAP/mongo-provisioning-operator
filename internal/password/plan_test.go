package password

import (
	"testing"
	"time"
)

func TestPlanCreateOnce(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	out, err := Plan(Input{Now: now, SpecGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Create || out.Rotate || out.Password == "" || out.Hash != Hash(out.Password) {
		t.Fatalf("create = %+v", out)
	}

	again, err := Plan(Input{
		Now: now, SpecGeneration: 1, StatusGeneration: 1,
		SecretPassword: out.Password, AppliedHash: out.Hash, StatusUsername: "app",
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.Create || again.Rotate || again.Password != out.Password {
		t.Fatalf("steady = %+v", again)
	}
}

func TestPlanNoSuffixDoesNotRotate(t *testing.T) {
	now := time.Now()
	out, err := Plan(Input{
		Now: now, SpecGeneration: 2, StatusGeneration: 1,
		SecretPassword: "same", AppliedHash: Hash("same"), StatusUsername: "app",
		RotateEvery: time.Hour, RotatedAt: now.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Rotate || out.Create {
		t.Fatalf("rotated without suffix: %+v", out)
	}
}

func TestPlanSecretMissingAndDrift(t *testing.T) {
	out, err := Plan(Input{AppliedHash: Hash("old"), StatusUsername: "app", SpecGeneration: 1, StatusGeneration: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !out.SecretMissing {
		t.Fatalf("missing = %+v", out)
	}

	out, err = Plan(Input{
		SecretPassword: "edited", AppliedHash: Hash("old"), StatusUsername: "app",
		SpecGeneration: 1, StatusGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.SecretDrift || out.Rotate {
		t.Fatalf("drift = %+v", out)
	}
}

func TestPlanRotationKeepsPreviousThenDropsIt(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	first, err := Plan(Input{
		Now: now, Suffix: true, SpecGeneration: 2, StatusGeneration: 1,
		Retention: 5 * time.Minute, SecretPassword: "old", AppliedHash: Hash("old"),
		StatusUsername: "appaaaa",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Rotate || !first.Create || first.PreviousPassword != "old" || first.Password == "old" {
		t.Fatalf("first rotation = %+v", first)
	}
	if !first.RetainedUntil.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("retained until %s", first.RetainedUntil)
	}

	second, err := Plan(Input{
		Now: now.Add(time.Minute), Suffix: true, SpecGeneration: 3, StatusGeneration: 2,
		Retention: 5 * time.Minute, SecretPassword: first.Password, AppliedHash: first.Hash,
		SecretPrevious: "old", StatusUsername: "appbbbb", RetainedUntil: first.RetainedUntil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Rotate || !second.DropPrevious || second.PreviousPassword != first.Password {
		t.Fatalf("second rotation = %+v", second)
	}

	expired, err := Plan(Input{
		Now: second.RetainedUntil.Add(time.Second), Suffix: true,
		SpecGeneration: 3, StatusGeneration: 3,
		SecretPassword: second.Password, AppliedHash: second.Hash,
		SecretPrevious: first.Password, RetainedUntil: second.RetainedUntil,
		StatusUsername: "appcccc",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !expired.DropPrevious || expired.Rotate || expired.PreviousPassword != "" || !expired.RetainedUntil.IsZero() {
		t.Fatalf("expired = %+v", expired)
	}
}

func TestPlanPendingFinishesSamePassword(t *testing.T) {
	now := time.Now()
	out, err := Plan(Input{
		Now: now, Suffix: true, SpecGeneration: 2, StatusGeneration: 1,
		SecretPassword: "new", SecretPrevious: "old", AppliedHash: Hash("old"),
		StatusUsername: "appaaaa", PendingUsername: "appbbbb",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Create || out.Rotate || out.Password != "new" || out.Hash != Hash("new") {
		t.Fatalf("pending = %+v", out)
	}

	cleared, err := Plan(Input{
		Now: now, Suffix: true, SpecGeneration: 2, StatusGeneration: 2,
		SecretPassword: "new", AppliedHash: Hash("new"),
		StatusUsername: "appbbbb", PendingUsername: "appbbbb",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cleared.ClearPending || cleared.Rotate || cleared.Create {
		t.Fatalf("clear pending = %+v", cleared)
	}
}
