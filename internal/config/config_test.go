package config

import "testing"

func TestMappings(t *testing.T) {
	m := Mappings{}
	if err := m.Add("8080:127.0.0.1:3000"); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"8080:127.0.0.2:1", "1:10.0.0.1:1", "-1:127.0.0.1:2", "1:localhost:1", "65536:127.0.0.1:1", "1:127.0.0.1:0", "1:::1:2"} {
		if m.Add(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"", "1,1", "0", "1,70000", "8080,"} {
		if _, err := Allowed(s); err == nil {
			t.Errorf("allowed %q", s)
		}
	}
}
