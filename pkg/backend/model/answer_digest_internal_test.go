package model

import (
	"slices"
	"strings"
	"testing"
)

func TestHistoryTail_AMessageFitsUpToTheLastByteOfTheBudget(t *testing.T) {
	const room = 100
	// A message is counted with its separator, three bytes a token.
	exact := strings.Repeat("a", 3*room-len(historySeparator))
	for name, tc := range map[string]struct {
		messages []string
		want     []string
		omitted  int
	}{
		"exactly the rest":         {[]string{exact}, []string{exact}, 0},
		"one byte more stops":      {[]string{"early", exact + "b"}, []string{}, 2},
		"the walk ends at a gap":   {[]string{"x", exact + "b", "y"}, []string{"y"}, 2},
		"nothing left of the rest": {[]string{"x", exact}, []string{exact}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			tail, omitted := historyTail(tc.messages, room)
			if !slices.Equal(tail, tc.want) || omitted != tc.omitted {
				t.Errorf("tail of %d, omitted %d; want %d, %d", len(tail), omitted, len(tc.want), tc.omitted)
			}
		})
	}
}

func TestHistoryTail_NoRoomKeepsNothing(t *testing.T) {
	if tail, omitted := historyTail([]string{"a", "b"}, -5); len(tail) != 0 || omitted != 2 {
		t.Errorf("tail = %q, omitted = %d", tail, omitted)
	}
}
