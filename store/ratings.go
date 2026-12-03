package store

import "time"

// Rating is a personal 1–5 star rating; stars 0 is a tombstone (cleared).
type Rating struct {
	ComicID   string    `json:"comic_id"`
	Stars     int       `json:"stars"`
	RatedAt   int64     `json:"rated_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UpsertRating applies r only if its rated_at (unix ms) is newer than the
// stored one; otherwise ErrStaleWrite. updated_at is the server clock so
// delta sync works whatever the client clock says.
func (s *Store) UpsertRating(r Rating) error {
	res, err := s.db.Exec(`
		INSERT INTO ratings (comic_id, stars, rated_at, updated_at)
		VALUES (?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(comic_id) DO UPDATE SET
			stars = excluded.stars,
			rated_at = excluded.rated_at,
			updated_at = CURRENT_TIMESTAMP
		WHERE excluded.rated_at > ratings.rated_at
	`, r.ComicID, r.Stars, r.RatedAt)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrStaleWrite
	}
	return nil
}

func (s *Store) ListRatingsUpdatedSince(sinceUnixSec int64) ([]Rating, error) {
	rows, err := s.db.Query(`
		SELECT comic_id, stars, rated_at, updated_at
		FROM ratings
		WHERE CAST(strftime('%s', updated_at) AS INTEGER) > ?
	`, sinceUnixSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Rating
	for rows.Next() {
		var r Rating
		if err := rows.Scan(&r.ComicID, &r.Stars, &r.RatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}
