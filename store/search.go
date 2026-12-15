package store

import "strings"

// IssueHit is one issue search result.
type IssueHit struct {
	ID         string `json:"id"`
	SeriesID   string `json:"series_id"`
	SeriesName string `json:"series_name"`
	Number     string `json:"number"`
	Filename   string `json:"filename"`
	Title      string `json:"title"`
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// SearchIssues returns issues where every word of q appears in the series
// name, number, filename or enriched title (case-insensitive).
func (s *Store) SearchIssues(q string, limit int) ([]IssueHit, error) {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return nil, nil
	}
	query := `SELECT i.id, i.series_id, se.name, i.number, i.filename, coalesce(e.title, '')
		FROM issues i JOIN series se ON se.id = i.series_id
		LEFT JOIN issue_enrichment e ON e.issue_id = i.id
		WHERE 1=1`
	var args []any
	for _, w := range words {
		query += ` AND lower(se.name || ' ' || i.number || ' ' || i.filename || ' ' || coalesce(e.title, '')) LIKE '%' || ? || '%' ESCAPE '\'`
		args = append(args, likeEscaper.Replace(w))
	}
	query += ` ORDER BY se.name, i.position LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IssueHit
	for rows.Next() {
		var h IssueHit
		if err := rows.Scan(&h.ID, &h.SeriesID, &h.SeriesName, &h.Number, &h.Filename, &h.Title); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
