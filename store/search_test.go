package store

import "testing"

func seedSearch(t *testing.T) *Store {
	s := newTestStore(t)
	mustExec(t, s, `INSERT INTO series(id,name,folder_path) VALUES('sg','Saga','/c/Saga'),('bt','Batman','/c/Batman')`)
	for i, r := range [][]string{{"s11", "sg", "Saga 011.cbz", "11"}, {"s12", "sg", "Saga 012.cbz", "12"}, {"b12", "bt", "Batman 012.cbz", "12"}, {"b13", "bt", "Batman 013.cbz", "13"}} {
		mustExec(t, s, `INSERT INTO issues(id,series_id,filename,number,position) VALUES(?,?,?,?,?)`, r[0], r[1], r[2], r[3], i)
	}
	return s
}

func hitIDs(h []IssueHit) []string {
	var o []string
	for _, x := range h {
		o = append(o, x.ID)
	}
	return o
}

func TestSearchIssuesAllWords(t *testing.T) {
	s := seedSearch(t)
	got, err := s.SearchIssues("saga 12", 10)
	if err != nil || len(got) != 1 || got[0].ID != "s12" || got[0].SeriesName != "Saga" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, _ := s.SearchIssues("  ", 10); len(got) != 0 {
		t.Fatalf("blank query: %+v", got)
	}
}

func TestSearchIssuesByTitle(t *testing.T) {
	s := seedSearch(t)
	mustExec(t, s, `INSERT INTO issue_enrichment(issue_id,comicvine_issue_id,title,enriched_at) VALUES('b13',1,'The Long Halloween',0)`)
	got, err := s.SearchIssues("halloween", 10)
	if err != nil || len(got) != 1 || got[0].ID != "b13" || got[0].Title != "The Long Halloween" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSearchIssuesEscapesWildcards(t *testing.T) {
	s := seedSearch(t)
	mustExec(t, s, `INSERT INTO issues(id,series_id,filename,number,position) VALUES('p','sg','100% a_b.cbz','',9)`)
	for _, q := range []string{"%", "_", "100%", "a_b"} {
		got, _ := s.SearchIssues(q, 10)
		if len(got) != 1 || got[0].ID != "p" {
			t.Fatalf("%q: %+v", q, got)
		}
	}
}

func TestSearchIssuesLimit(t *testing.T) {
	s := seedSearch(t)
	got, _ := s.SearchIssues("c", 3)
	if len(got) != 3 || got[0].ID != "b12" {
		t.Fatalf("got %v", hitIDs(got))
	}
}
