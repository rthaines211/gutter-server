package store

import "testing"

func TestIssueDir(t *testing.T) {
	primary := "/lib/Rook: Exodus (2024)"
	cases := []struct{ id, filename, want string }{
		{PathToID("Rook: Exodus (2024)/a.cbz"), "a.cbz", primary},
		{PathToID("Rook Exodus (2024)/b.cbz"), "b.cbz", "/lib/Rook Exodus (2024)"},
		{"c1", "c.cbz", primary},                       // not a path-derived id
		{PathToID("b.cbz"), "b.cbz", primary},          // no folder component
		{PathToID("X (2024)/b.cbz"), "z.cbz", primary}, // id/filename disagree
	}
	for _, c := range cases {
		if got := IssueDir(primary, c.id, c.filename); got != c.want {
			t.Errorf("IssueDir(%q, %q) = %q, want %q", c.id, c.filename, got, c.want)
		}
	}
}

func TestIssueDirNested(t *testing.T) {
	SetLibraryRoots([]string{"/lib"})
	t.Cleanup(func() { SetLibraryRoots(nil) })
	id := PathToID("DC/Batman (2016)/Batman 001.cbz")
	if got := IssueDir("/lib/DC/Batman (2016)", id, "Batman 001.cbz"); got != "/lib/DC/Batman (2016)" {
		t.Fatalf("got %q", got)
	}
	twin := PathToID("Old/Batman (2016)/Batman 002.cbz")
	if got := IssueDir("/lib/DC/Batman (2016)", twin, "Batman 002.cbz"); got != "/lib/Old/Batman (2016)" {
		t.Fatalf("twin got %q", got)
	}
	if !InTwinFolder("/lib/DC/Batman (2016)", twin, "Batman 002.cbz") {
		t.Fatal("want twin")
	}
}

func TestIssueDirTopLevelUnchanged(t *testing.T) {
	id := PathToID("Saga/Saga 01.cbz")
	for _, roots := range [][]string{{"/lib"}, nil} {
		SetLibraryRoots(roots)
		if got := IssueDir("/lib/Saga", id, "Saga 01.cbz"); got != "/lib/Saga" {
			t.Fatalf("roots %v: got %q", roots, got)
		}
	}
	t.Cleanup(func() { SetLibraryRoots(nil) })
}

func TestNestedSeries(t *testing.T) {
	SetLibraryRoots([]string{"/lib", "/lib2"})
	t.Cleanup(func() { SetLibraryRoots(nil) })
	for path, want := range map[string]bool{
		"/lib/Saga":      false,
		"/lib/DC/Batman": true,
		"/lib2x/A/B":     false,
	} {
		if got := NestedSeries(path); got != want {
			t.Errorf("NestedSeries(%q) = %v, want %v", path, got, want)
		}
	}
	SetLibraryRoots(nil)
	if NestedSeries("/lib/DC/Batman") {
		t.Error("no roots: want false")
	}
}
