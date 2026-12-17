package httpx

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"stock-predictor/internal/proxyurl"
	"stock-predictor/internal/rules"
)

type recordingTransport struct{ agents []string }

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.agents = append(r.agents, req.Header.Get("User-Agent"))
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func TestTheClientSendsTheAgentItWasGiven(t *testing.T) {
	rec := &recordingTransport{}
	client := &http.Client{Transport: userAgentTransport{base: rec, ua: "Mozilla/5.0 stock-predictor"}}
	if _, err := client.Get("http://example.in/chart"); err != nil {
		t.Fatal(err)
	}
	if rec.agents[0] != "Mozilla/5.0 stock-predictor" {
		t.Fatalf("%q", rec.agents[0])
	}
}

func TestARequestKeepsTheAgentItSetItself(t *testing.T) {
	rec := &recordingTransport{}
	client := &http.Client{Transport: userAgentTransport{base: rec, ua: "Mozilla/5.0 stock-predictor"}}
	req, err := http.NewRequest(http.MethodGet, "http://example.in/chart", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 custom")
	if _, err := client.Do(req); err != nil {
		t.Fatal(err)
	}
	if rec.agents[0] != "Mozilla/5.0 custom" {
		t.Fatalf("%q", rec.agents[0])
	}
}

func TestAClientWithNoProxyNeverReadsTheEnvironment(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://10.0.0.9:3128")
	rt := &rules.Runtime{}
	client, err := Client(rt, 5)
	if err != nil {
		t.Fatal(err)
	}
	tr := baseTransport(t, client)
	if tr.Proxy != nil {
		t.Fatal("a client with no configured proxy must not consult the environment")
	}
}

func TestAConfiguredProxyCoversEveryHostButTheBypass(t *testing.T) {
	proxy, user, pass, bypass := "http://10.0.0.2:3128", "mohan", "secret", "localhost, .internal"
	rt := &rules.Runtime{Proxy: &proxy, ProxyUser: &user, ProxyPass: &pass, ProxyBypass: &bypass}
	client, err := ClientWith(rt, 5, "agent")
	if err != nil {
		t.Fatal(err)
	}
	tr := baseTransport(t, client)

	outside, err := http.NewRequest(http.MethodGet, "https://query1.finance.yahoo.com/chart", nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := tr.Proxy(outside)
	if err != nil || got == nil {
		t.Fatalf("a request outside the bypass got %v, %v", got, err)
	}
	if got.Host != "10.0.0.2:3128" {
		t.Fatalf("proxy host %q", got.Host)
	}
	if got.User == nil || got.User.String() != "mohan:secret" {
		t.Fatalf("proxy credentials %v", got.User)
	}

	inside, err := http.NewRequest(http.MethodGet, "http://localhost:8091/api/status", nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := tr.Proxy(inside); err != nil || u != nil {
		t.Fatalf("a bypassed host went to %v, %v", u, err)
	}
}

func TestAPastedProxyURLSendsItsCredentialsOnConnect(t *testing.T) {
	header := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header <- r.Header.Get("Proxy-Authorization")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	clean, user, pass := rules.SplitLegacyProxy("http://mohan:p%40ss@" + addr)
	rt := &rules.Runtime{Proxy: &clean, ProxyUser: user, ProxyPass: pass}
	client, err := ClientWith(rt, 5, "agent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Get("https://example.in/"); err == nil {
		t.Fatal("a refused CONNECT should fail")
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("mohan:p@ss"))
	if got := <-header; got != want {
		t.Fatalf("CONNECT carried %q, want %q", got, want)
	}
}

func baseTransport(t *testing.T, client *http.Client) *http.Transport {
	t.Helper()
	logged, ok := client.Transport.(logTransport)
	if !ok {
		t.Fatalf("transport is %T", client.Transport)
	}
	ua, ok := logged.base.(userAgentTransport)
	if !ok {
		t.Fatalf("wrapped transport is %T", logged.base)
	}
	tr, ok := ua.base.(*http.Transport)
	if !ok {
		t.Fatalf("base transport is %T", ua.base)
	}
	return tr
}

func TestACredentialledProxyURLShowsOnlyTheHost(t *testing.T) {
	if got := proxyurl.ProxyHost("http://user:secret@10.0.0.2:3128"); got != "10.0.0.2:3128" {
		t.Fatalf("got %q", got)
	}
	if got := proxyurl.ProxyHost("https://proxy.example.in"); got != "proxy.example.in" {
		t.Fatalf("got %q", got)
	}
	if got := proxyurl.ProxyHost("not a url"); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestABareHostAndPortIsNotAProxy(t *testing.T) {
	if err := proxyurl.ValidateProxy("10.0.0.2:3128"); err == nil {
		t.Fatal("bare host accepted")
	}
	if err := proxyurl.ValidateProxy("socks5://10.0.0.2:1080"); err == nil {
		t.Fatal("socks5 accepted")
	}
	if err := proxyurl.ValidateProxy("http://10.0.0.2:3128"); err != nil {
		t.Fatalf("http rejected: %v", err)
	}
	if err := proxyurl.ValidateProxy("https://user:pass@proxy.example.in:8443"); err != nil {
		t.Fatalf("credentialled https rejected: %v", err)
	}
}
