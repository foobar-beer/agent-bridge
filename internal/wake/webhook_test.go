package wake

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The address of the tests has a part that must never appear anywhere.
const hiddenPath, secret = "/hook/half-a-secret", "the-other-half"

var server *httptest.Server
var requests = make(chan *http.Request, 10)

func TestMain(m *testing.M) {
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Header.Set("Test-Body", string(raw))
		requests <- r
		switch r.URL.Query().Get("answer") {
		case "redirect":
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		case "refuse":
			http.Error(w, "text of the service", http.StatusUnauthorized)
		case "never":
			<-r.Context().Done()
		}
	}))
	roots = x509.NewCertPool()
	roots.AddCert(server.Certificate())
	code := m.Run()
	server.Close()
	os.Exit(code)
}

func hook(answer string) Method {
	return Method{Type: Webhook, URL: server.URL + hiddenPath + "?answer=" + answer, Secret: secret}
}

func TestTheRequestIsSignedAndSaysNothing(t *testing.T) {
	// The example of the GitHub documentation.
	if got := signature("It's a Secret to Everybody", "Hello, World!"); got != "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17" {
		t.Errorf("the signature is %s", got)
	}
	m := hook("")
	if res := m.Do(t.Context(), nil); res != (Result{Accepted, "HTTP 200", 200}) {
		t.Fatalf("the result is %+v", res)
	}
	r := <-requests
	if r.Method != "POST" || r.Header.Get("Test-Body") != "{}" || r.Header.Get("X-Hub-Signature-256") != signature(secret, "{}") || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("the request is %s %v", r.Method, r.Header)
	}
	if all := fmt.Sprint(r.Header); r.Header.Get("Authorization") != "" || strings.Contains(all, secret) {
		t.Errorf("a signed request contains the secret: %s", all)
	}
	m.Bearer = true
	m.Do(t.Context(), nil)
	r = <-requests
	if r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("X-Hub-Signature-256") != "" {
		t.Errorf("the headers with bearer are %v", r.Header)
	}
}

func TestResultsNeverContainTheAddressOrTheSecret(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	for _, c := range []struct {
		name, url string
		outcome   Outcome
		detail    string
		requests  int
	}{
		{"an error", hook("refuse").URL, Refused, "HTTP 401", 1},
		{"a redirect", hook("redirect").URL, Refused, "HTTP 307, a redirect is not followed", 1},
		{"no answer", hook("never").URL, Unanswered, "no answer: nothing came within 10s", 1},
		{"nobody listens", "https://" + closed.Addr().String() + hiddenPath, Unreachable, "connection refused", 0},
		{"no TLS", strings.Replace(server.URL, "https", "http", 1) + hiddenPath, Unreachable, "https://", 0},
	} {
		limit := Timeout
		if c.outcome == Unanswered {
			limit = time.Second
		}
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		m := Method{Type: Webhook, URL: c.url, Secret: secret}
		res := m.Do(ctx, nil)
		cancel()
		if res.Outcome != c.outcome || !strings.Contains(res.Detail, c.detail) {
			t.Errorf("%s: the result is %+v", c.name, res)
		}
		if len(requests) != c.requests {
			t.Errorf("%s: %d requests arrived, want %d", c.name, len(requests), c.requests)
		}
		for len(requests) > 0 {
			<-requests
		}
		for _, text := range []string{fmt.Sprintf("%+v", res), fmt.Sprintf("%v %+v %#v %s", m, m, m, m), m.Target()} {
			if strings.Contains(text, "half") {
				t.Errorf("%s: a text contains a secret: %s", c.name, text)
			}
		}
	}
}

func TestCheck(t *testing.T) {
	for want, m := range map[string]Method{
		"has to start with https://": {Type: Webhook, URL: "http://example.com" + hiddenPath, Secret: secret},
		"not a complete web address": {Type: Webhook, URL: "half %zz", Secret: secret},
		"secret is empty":            {Type: Webhook, URL: "https://example.com" + hiddenPath},
		"contains a space":           {Type: Webhook, URL: "https://example.com" + hiddenPath, Secret: "half and half"},
		"does not know":              {Type: "carrier-pigeon"},
	} {
		if err := m.Check(); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "half") {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	// What is stored comes back.
	raw, err := json.Marshal(hook(""))
	var m Method
	if err != nil || json.Unmarshal(raw, &m) != nil || !reflect.DeepEqual(m, hook("")) {
		t.Errorf("%v %#v", err, m)
	}
}
