package client_test

import (
	"testing"

	"github.com/arketov/iterion/pkg/weeek/client"
)

// The comment list is read by pages: a comment that repeats between two pages
// is kept once, and a list that announces more and gives nothing new breaks the
// contract instead of being read for ever.
func TestCommentList_PagesAreJoinedAndAListThatStandsStillIsRefused(t *testing.T) {
	page := func(more bool, ids ...string) client.CommentPage {
		p := client.CommentPage{HasMore: more}
		for _, id := range ids {
			p.Comments = append(p.Comments, client.Comment{ID: id})
		}
		return p
	}
	var list client.CommentList
	if list.Comments() == nil {
		t.Error("an empty list is nil")
	}
	if done, err := list.Add(page(true, "1", "2")); done || err != nil {
		t.Fatalf("first page: done=%v err=%v", done, err)
	}
	if done, err := list.Add(page(false, "2", "3")); !done || err != nil {
		t.Fatalf("last page: done=%v err=%v", done, err)
	}
	if got := list.Comments(); len(got) != 3 || got[2].ID != "3" || list.Offset() != 4 {
		t.Fatalf("comments = %+v, offset %d", got, list.Offset())
	}

	var stuck client.CommentList
	if _, err := stuck.Add(page(true, "1")); err != nil {
		t.Fatal(err)
	}
	if _, err := stuck.Add(page(true, "1")); err == nil {
		t.Fatal("a list that gives nothing new is accepted")
	}
}
