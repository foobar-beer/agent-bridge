package wake

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/foobar-beer/agent-bridge/internal/app"
)

// Timeout is how long one request may take.
const Timeout = 10 * time.Second

// roots replaces the certificates of the system in tests.
var roots *x509.CertPool

// body is the whole content of a request. It says nothing about the mailbox.
const body = "{}"

// CheckURL says what is wrong with the address of a webhook, without repeating it.
func CheckURL(address string) error {
	// The error of url.Parse repeats the address.
	u, err := url.Parse(address)
	switch {
	case err != nil || u.Host == "":
		return errors.New("the URL is not a complete web address")
	case u.Scheme != "https":
		return errors.New("the URL has to start with https://")
	}
	return nil
}

func (m Method) checkWebhook() error {
	if err := CheckURL(m.URL); err != nil {
		return err
	}
	switch {
	case m.Secret == "":
		return errors.New("the secret is empty")
	case strings.ContainsFunc(m.Secret, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
		return errors.New("the secret contains a space or a control character")
	}
	return nil
}

func (m Method) shortURL() string {
	u, err := url.Parse(m.URL)
	if err != nil {
		return "unknown"
	}
	return u.Scheme + "://" + u.Host + "/…"
}

// signature signs a request body the way GitHub does it for its webhooks.
func signature(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (m Method) post(ctx context.Context) Result {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var sent atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(i httptrace.WroteRequestInfo) { sent.Store(i.Err == nil) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.URL, strings.NewReader(body))
	if err != nil {
		return Result{Outcome: Unreachable, Detail: "the URL cannot be used"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", app.Name)
	if m.Bearer {
		req.Header.Set("Authorization", "Bearer "+m.Secret)
	} else {
		req.Header.Set("X-Hub-Signature-256", signature(m.Secret, body))
	}
	client := http.Client{
		Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}},
		// Another address would get the signature or the secret.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		// The error of the client repeats the address, the one inside of it does not.
		var e *url.Error
		if errors.As(err, &e) {
			err = e.Err
		}
		reason := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			reason = fmt.Sprintf("nothing came within %s", Timeout)
		}
		if sent.Load() {
			return Result{Outcome: Unanswered, Detail: "no answer: " + reason}
		}
		return Result{Outcome: Unreachable, Detail: "no connection: " + reason}
	}
	resp.Body.Close()
	status := fmt.Sprintf("HTTP %d", resp.StatusCode)
	switch resp.StatusCode / 100 {
	case 2:
		return Result{Accepted, status, resp.StatusCode}
	case 3:
		return Result{Refused, status + ", a redirect is not followed", resp.StatusCode}
	}
	return Result{Refused, status, resp.StatusCode}
}
