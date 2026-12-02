package db

import "time"

// UserLibraryStats contains aggregated library statistics scoped to a single user.
type UserLibraryStats struct {
	TotalPapers      int             `json:"total_papers"`
	TotalPages       int             `json:"total_pages"`
	TotalCollections int             `json:"total_collections"`
	TotalCitations   int             `json:"total_citations"`
	TotalQueries     int             `json:"total_queries"`
	PapersByYear     []YearCount     `json:"papers_by_year"`
	TopVenues        []VenueCount    `json:"top_venues"`
	RecentPapers     []RecentPaper   `json:"recent_papers"`
	VenueTypes       VenueTypeBreak  `json:"venue_types"`
	TrendingPapers   []TrendingPaper `json:"trending_papers"`
}

type TrendingPaper struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Authors     string `json:"authors"`
	PubYear     string `json:"pub_year"`
	RecentCites int    `json:"recent_cites"`
	TotalCites  int    `json:"total_cites"`
}

type YearCount struct {
	Year  string `json:"year"`
	Count int    `json:"count"`
}

type VenueCount struct {
	Venue string `json:"venue"`
	Count int    `json:"count"`
}

type RecentPaper struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Authors     string `json:"authors"`
	PubYear     string `json:"pub_year"`
	Venue       string `json:"venue"`
	Collection  string `json:"collection"`
	CreatedAt   string `json:"created_at"`
}

type VenueTypeBreak struct {
	Conference int `json:"conference"`
	Journal    int `json:"journal"`
	Other      int `json:"other"`
}

// GetUserLibraryStats computes dashboard statistics for a single user.
func GetUserLibraryStats(userID string) (*UserLibraryStats, error) {
	stats := &UserLibraryStats{
		PapersByYear:   []YearCount{},
		TopVenues:      []VenueCount{},
		RecentPapers:   []RecentPaper{},
		TrendingPapers: []TrendingPaper{},
	}

	// Total papers + total pages
	if err := DB.QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(page_count), 0)
		FROM documents WHERE user_id = $1 AND deleted_at IS NULL
	`, userID).Scan(&stats.TotalPapers, &stats.TotalPages); err != nil {
		return nil, err
	}

	// Total distinct collections
	if err := DB.QueryRow(`
		SELECT COUNT(DISTINCT collection)
		FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND collection != ''
	`, userID).Scan(&stats.TotalCollections); err != nil {
		return nil, err
	}

	// Total citations extracted
	if err := DB.QueryRow(`
		SELECT COUNT(*)
		FROM document_citations c
		JOIN documents d ON d.id = c.document_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
	`, userID).Scan(&stats.TotalCitations); err != nil {
		return nil, err
	}

	// Total conversations
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM conversations WHERE user_email = $1
	`, userID).Scan(&stats.TotalQueries); err != nil {
		return nil, err
	}

	// Papers by publication year (non-empty only)
	rows, err := DB.Query(`
		SELECT pub_year, COUNT(*) as cnt
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND pub_year != ''
		GROUP BY pub_year
		ORDER BY pub_year
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var yc YearCount
		if err := rows.Scan(&yc.Year, &yc.Count); err != nil {
			return nil, err
		}
		stats.PapersByYear = append(stats.PapersByYear, yc)
	}

	// Top venues (up to 8)
	rows2, err := DB.Query(`
		SELECT venue, COUNT(*) as cnt
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL AND venue != ''
		GROUP BY venue
		ORDER BY cnt DESC, venue
		LIMIT 8
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var vc VenueCount
		if err := rows2.Scan(&vc.Venue, &vc.Count); err != nil {
			return nil, err
		}
		stats.TopVenues = append(stats.TopVenues, vc)
	}

	// Venue type breakdown
	DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND venue_type = 'conference'`, userID).Scan(&stats.VenueTypes.Conference)
	DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND venue_type = 'journal'`, userID).Scan(&stats.VenueTypes.Journal)
	DB.QueryRow(`SELECT COUNT(*) FROM documents WHERE user_id = $1 AND deleted_at IS NULL AND (venue_type = '' OR venue_type NOT IN ('conference', 'journal'))`, userID).Scan(&stats.VenueTypes.Other)

	// Recent 5 papers
	rows3, err := DB.Query(`
		SELECT id, description, authors, pub_year, venue, collection, created_at
		FROM documents
		WHERE user_id = $1 AND deleted_at IS NULL
		ORDER BY created_at DESC
		LIMIT 5
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows3.Close()
	for rows3.Next() {
		var rp RecentPaper
		var t time.Time
		if err := rows3.Scan(&rp.ID, &rp.Description, &rp.Authors, &rp.PubYear, &rp.Venue, &rp.Collection, &t); err != nil {
			return nil, err
		}
		rp.CreatedAt = t.Format(time.RFC3339)
		stats.RecentPapers = append(stats.RecentPapers, rp)
	}

	// Trending papers: most cited in the last 3 years (by citing_papers pub_year).
	rows4, err := DB.Query(`
		SELECT d.id, d.description, d.authors, d.pub_year,
		       COUNT(*) FILTER (WHERE cp.pub_year ~ '^\d{4}$' AND cp.pub_year::int >= EXTRACT(YEAR FROM NOW())::int - 3) AS recent_cites,
		       COUNT(*) AS total_cites
		FROM documents d
		JOIN citing_papers cp ON cp.document_id = d.id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		GROUP BY d.id, d.description, d.authors, d.pub_year
		HAVING COUNT(*) FILTER (WHERE cp.pub_year ~ '^\d{4}$' AND cp.pub_year::int >= EXTRACT(YEAR FROM NOW())::int - 3) > 0
		ORDER BY recent_cites DESC
		LIMIT 5
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows4.Close()
	for rows4.Next() {
		var tp TrendingPaper
		if err := rows4.Scan(&tp.ID, &tp.Description, &tp.Authors, &tp.PubYear, &tp.RecentCites, &tp.TotalCites); err != nil {
			return nil, err
		}
		stats.TrendingPapers = append(stats.TrendingPapers, tp)
	}

	return stats, nil
}
