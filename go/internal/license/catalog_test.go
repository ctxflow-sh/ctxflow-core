package license

import "testing"

func TestCheckCatalog(t *testing.T) {
	cases := []struct {
		name    string
		defs    []FeatureDef
		wantErr bool
	}{
		{"empty", nil, false},
		{"paid feature", []FeatureDef{{Name: "sso", Label: "SSO"}}, false},
		{"always free", []FeatureDef{{Name: "sso"}, {Name: "ingest"}}, true},
	}
	for _, c := range cases {
		if err := checkCatalog(c.defs); (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
		}
	}
}

func TestShippedCatalogHasNoAlwaysFree(t *testing.T) {
	if err := checkCatalog(ActiveFeatures()); err != nil {
		t.Fatal(err)
	}
	for _, name := range alwaysFree {
		if !IsAlwaysFree(name) {
			t.Errorf("%q must be always free", name)
		}
	}
}
