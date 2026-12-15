package store

import (
	"testing"
	"time"
)

func TestTouchDeviceKeepsFirstSeen(t *testing.T) {
	s := newTestStore(t)
	t1 := time.UnixMilli(1_700_000_000_000)
	t2 := t1.Add(time.Hour)
	if err := s.TouchDevice(SeenDevice{ID: "d1", Name: "old", IP: "1.1.1.1", FirstSeen: t1, LastSeen: t1}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchDevice(SeenDevice{ID: "d1", Name: "new", IP: "2.2.2.2", FirstSeen: t2, LastSeen: t2}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListSeenDevices()
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	d := got[0]
	if !d.FirstSeen.Equal(t1) || !d.LastSeen.Equal(t2) || d.Name != "new" || d.IP != "2.2.2.2" {
		t.Fatalf("got %+v", d)
	}
}
