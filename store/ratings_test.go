package store

import (
	"errors"
	"testing"
	"time"
)

func starsOf(t *testing.T, s *Store, id string) int {
	t.Helper()
	list, err := s.ListRatingsUpdatedSince(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.ComicID == id {
			return r.Stars
		}
	}
	t.Fatalf("%s not listed", id)
	return -1
}

func TestRatingUpsertNewerWins(t *testing.T) {
	s := newTestStore(t)
	if err := s.UpsertRating(Rating{ComicID: "c1", Stars: 4, RatedAt: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertRating(Rating{ComicID: "c1", Stars: 2, RatedAt: 900}); !errors.Is(err, ErrStaleWrite) {
		t.Fatalf("want ErrStaleWrite, got %v", err)
	}
	if got := starsOf(t, s, "c1"); got != 4 {
		t.Fatalf("stars = %d, want 4", got)
	}
	if err := s.UpsertRating(Rating{ComicID: "c1", Stars: 5, RatedAt: 1100}); err != nil {
		t.Fatal(err)
	}
	if got := starsOf(t, s, "c1"); got != 5 {
		t.Fatalf("stars = %d, want 5", got)
	}
}

func TestRatingClearIsTombstone(t *testing.T) {
	s := newTestStore(t)
	s.UpsertRating(Rating{ComicID: "c1", Stars: 4, RatedAt: 1000})
	if err := s.UpsertRating(Rating{ComicID: "c1", Stars: 0, RatedAt: 1100}); err != nil {
		t.Fatal(err)
	}
	if got := starsOf(t, s, "c1"); got != 0 {
		t.Fatalf("stars = %d, want 0", got)
	}
	if err := s.UpsertRating(Rating{ComicID: "c1", Stars: 3, RatedAt: 1050}); !errors.Is(err, ErrStaleWrite) {
		t.Fatalf("want ErrStaleWrite, got %v", err)
	}
}

func TestRatingSyncUsesServerClock(t *testing.T) {
	s := newTestStore(t)
	if err := s.UpsertRating(Rating{ComicID: "c1", Stars: 4, RatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListRatingsUpdatedSince(time.Now().Unix() - 60)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ComicID != "c1" {
		t.Fatalf("got %+v", list)
	}
}
