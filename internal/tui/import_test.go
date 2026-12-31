package tui

import (
	"testing"

	"github.com/foobar-beer/agent-bridge/internal/store"
)

// alpha is a member that is live. It is not the alpha of the imported conversation.
func TestAnImportedConversationInTheApp(t *testing.T) {
	s := newScreen(t)
	s.start()
	owner, err := s.agents.MemberByName(s.Context(), "owner")
	s.check(err)
	_, err = s.agents.Import(s.Context(), owner, []store.History{{Title: "Old plan", Messages: []store.PastMessage{
		{From: "alpha", To: []string{"beta"}, SentAt: s.now.AddDate(0, -1, 0), Body: "# Old plan\n\nfirst text", Answers: -1},
		{From: "beta", To: []string{"alpha"}, SentAt: s.now.AddDate(0, -1, 0), Body: "# My answer\n\nsecond text", Answers: 0},
	}}}, false)
	s.check(err)
	s.clock()
	s.shows("OTHER THREADS", "t1 Old plan", "2025-12-01", "done  alpha (imported), beta (imported)")
	s.hides("not seen", "UNREAD", "NEEDS YOU")

	s.press("enter")
	s.shows("alpha (imported)  m1  2025-12-01", "# Old plan", "first text", "beta (imported)  m2  2025-12-01  answers m1", "# My answer", "second text", "Done.")
	s.press("r")
	s.shows("nobody else is left here")
	s.press("esc", "esc", "ctrl+x", "y")
	s.clock()
	s.shows("There are no threads yet")
}
