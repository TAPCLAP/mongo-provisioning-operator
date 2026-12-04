package secrettpl

import "testing"

const (
	primaryHost   = "db1-1.internal"
	secondaryHost = "db1-2.internal"
)

func TestRenderTemplatesAndEntries(t *testing.T) {
	out, err := Render(map[string]string{
		"USERNAME": "{{ .Username }}",
		"URI":      "{{ .URI }}",
		"PRIMARY":  "{{ .Primary.Host }}:{{ .Primary.Port }}",
	}, []Entry{{
		ForEach: "members",
		Key:     "{{ .Item.Name | upper }}_HOST",
		Value:   "{{ .Item.Host }}",
	}, {
		ForEach: "members",
		Key:     "MEMBER_{{ .Item.Index }}_HOST",
		Value:   "{{ .Item.Host }}",
	}}, Data{
		Username: "payments_app",
		Password: "secret",
		URI:      "mongodb://payments_app:secret@db1-1.internal:27017/",
		Primary:  Endpoint{Name: "db1-1", Host: primaryHost, Port: 27017, Index: 1},
		Members: []Endpoint{
			{Name: "db1-1", Host: primaryHost, Port: 27017, Index: 1},
			{Name: "db1-2", Host: secondaryHost, Port: 27017, Index: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out["USERNAME"] != "payments_app" || out["PRIMARY"] != primaryHost+":27017" {
		t.Fatalf("%#v", out)
	}
	if out["DB1-1_HOST"] != primaryHost || out["DB1-2_HOST"] != secondaryHost || out["MEMBER_1_HOST"] != primaryHost || out["MEMBER_2_HOST"] != secondaryHost {
		t.Fatalf("%#v", out)
	}
}

func TestRenderAttributes(t *testing.T) {
	out, err := Render(map[string]string{
		"PUBLIC": "{{ .Primary.Attributes.publicHost }}",
	}, []Entry{{
		ForEach: "members",
		Key:     "{{ .Item.Name | upper }}_ZONE",
		Value:   "{{ .Item.Attributes.zone }}",
	}}, Data{
		Primary: Endpoint{Name: "db1-1", Host: primaryHost, Attributes: map[string]string{"publicHost": "db.example.com"}},
		Members: []Endpoint{
			{Name: "db1-1", Attributes: map[string]string{"zone": "a"}},
			{Name: "db1-2", Attributes: map[string]string{"zone": "b"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out["PUBLIC"] != "db.example.com" || out["DB1-1_ZONE"] != "a" || out["DB1-2_ZONE"] != "b" {
		t.Fatalf("%#v", out)
	}
}

func TestRenderRejectsEnv(t *testing.T) {
	if _, err := Render(map[string]string{"X": `{{ env "HOME" }}`}, nil, Data{}); err == nil {
		t.Fatal("env function should be unavailable")
	}
}

func TestRenderRejectsBadKey(t *testing.T) {
	if _, err := Render(map[string]string{"bad key": "value"}, nil, Data{}); err == nil {
		t.Fatal("expected invalid key")
	}
}

func TestRenderRejectsMissingAttribute(t *testing.T) {
	if _, err := Render(map[string]string{
		"PUBLIC": "{{ .Primary.Attributes.publicHost }}",
	}, nil, Data{Primary: Endpoint{Name: "db1-1"}}); err == nil {
		t.Fatal("missing attribute key should fail render")
	}
}
