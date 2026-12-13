package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestFileValues(t *testing.T) {
	got, err := decode(strings.NewReader(`{
 "key":"keys/id.key","authorized-key":"/etc/client.pub",
 "log-file":"peer.log","allow-ports":[8080,8443],"daemon":true
 }`), "/tmp/conf")
	want := map[string][]string{
		"key": {"/tmp/conf/keys/id.key"}, "authorized-key": {"/etc/client.pub"},
		"log-file": {"/tmp/conf/peer.log"}, "allow-ports": {"8080,8443"}, "daemon": {"true"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestRejectInvalidJSONConfig(t *testing.T) {
	for _, s := range []string{
		"", "null", "[]", `{"listen":`, `{"daemon":"true"}`, `{"daemon":null}`,
		`{"forward":"bad"}`, `{"allow-ports":["8080"]}`, `{"config":"other.json"}`,
		`{"key":"one","key":"two"}`, `{} {}`, `{"unexpected":1}`,
	} {
		if _, err := decode(strings.NewReader(s), "."); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
