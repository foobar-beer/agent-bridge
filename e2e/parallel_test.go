package e2e

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every sender is a sequence of real processes and all senders run at once. They also create the
// database together, which is the moment with the most locking.
func TestParallelSendersLoseAndDuplicateNothing(t *testing.T) {
	const senders, each = 16, 12
	b := newBox(t)
	b.configure(`{"pause": {"enabled": false}}`)

	var mu sync.Mutex
	reported := map[int64]string{}
	parallel := func(fn func(n int) error) {
		t.Helper()
		var wg sync.WaitGroup
		for n := range senders {
			wg.Go(func() {
				if err := fn(n); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
	}
	call := func(args ...string) (string, error) {
		r, err := exec1(b.command(bridge, args...))
		if err == nil && r.code != 0 {
			err = fmt.Errorf("%q: exit code %d: %s", args, r.code, r.errOut)
		}
		return r.out, err
	}

	parallel(func(n int) error {
		_, err := call("join", fmt.Sprintf("sender-%d", n), "--client", "script", "--session", fmt.Sprint(n))
		return err
	})
	b.member("receiver")
	w := b.watch(bridge, "watch", "--as", "receiver")
	shared := b.send("--as", "sender-0", "--to", "receiver", "--title", "Shared", "start")
	w.expect(5*time.Second, shared.ID)

	parallel(func(n int) error {
		for i := range each {
			body := fmt.Sprintf("message %d of sender %d", i, n)
			target := []string{"--thread", fmt.Sprintf("t%d", shared.ThreadID)}
			if i%3 == 0 {
				target = []string{"--to", "receiver", "--title", body}
			}
			out, err := call(append([]string{"send", "--json", "--as", fmt.Sprintf("sender-%d", n), body}, target...)...)
			if err != nil {
				return err
			}
			var s sent
			if err := json.Unmarshal([]byte(out), &s); err != nil {
				return err
			}
			mu.Lock()
			if old, ok := reported[s.ID]; ok {
				t.Errorf("m%d was reported for %q and for %q", s.ID, old, body)
			}
			reported[s.ID] = body
			mu.Unlock()
		}
		return nil
	})
	if len(reported) != senders*each {
		t.Fatalf("%d messages were reported as sent, want %d", len(reported), senders*each)
	}

	// Every message is stored and delivered once, with the body its sender gave.
	type export struct {
		Threads []struct {
			Messages []struct {
				ID         int64  `json:"id"`
				Body       string `json:"body"`
				Deliveries []struct {
					To string `json:"to"`
				} `json:"deliveries"`
			} `json:"messages"`
		} `json:"threads"`
	}
	stored := map[string]int{}
	for _, th := range parseJSON[export](t, b.ok("export", "--json")).Threads {
		for _, m := range th.Messages {
			if m.ID == shared.ID {
				continue
			}
			stored[m.Body]++
			if reported[m.ID] != m.Body {
				t.Errorf("m%d contains %q, its sender wrote %q", m.ID, m.Body, reported[m.ID])
			}
			got := 0
			for _, d := range m.Deliveries {
				if d.To == "receiver" {
					got++
				}
			}
			if got != 1 {
				t.Errorf("m%d was delivered %d times", m.ID, got)
			}
		}
	}
	for _, body := range reported {
		if stored[body] != 1 {
			t.Errorf("%q is stored %d times", body, stored[body])
		}
	}
	if len(stored) != senders*each {
		t.Errorf("%d messages are stored, want %d", len(stored), senders*each)
	}

	// The watcher that ran meanwhile announced every message once.
	announced := map[string]int{}
	for range reported {
		id, _, _ := strings.Cut(w.next(10*time.Second), " ")
		announced[id]++
	}
	for id := range reported {
		if n := announced[fmt.Sprintf("m%d", id)]; n != 1 {
			t.Errorf("m%d was announced %d times", id, n)
		}
	}
	w.silent(1200 * time.Millisecond)
}
