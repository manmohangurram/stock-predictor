package proxyurl

import (
	"strings"
	"testing"
)

func TestAnInvalidProxyErrorNeverEchoesThePassword(t *testing.T) {
	cases := []string{
		"http://mohan:s3cret@[bad",
		"http://mohan:s3cret@10.0.0.2:notaport",
		"http://mohan%zz:s3cret@10.0.0.2:3128",
	}
	for _, raw := range cases {
		err := ValidateProxy(raw)
		if err == nil {
			t.Fatalf("%q was accepted", raw)
		}
		if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "mohan") {
			t.Fatalf("the error leaks the credentials: %q", err.Error())
		}
	}
}

func TestAValidProxyWithCredentialsPasses(t *testing.T) {
	if err := ValidateProxy("http://mohan:p%40ss@10.0.0.2:3128"); err != nil {
		t.Fatal(err)
	}
}
