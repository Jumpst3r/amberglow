package db

import (
	"fmt"
	"strings"
)

// AcademicField is a top-level research domain.
type AcademicField struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
}

// AcademicSubcategory is a sub-area within a field.
type AcademicSubcategory struct {
	ID        int    `json:"id"`
	FieldID   int    `json:"field_id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
}

// AcademicVenue is a conference or journal associated with a subcategory.
type AcademicVenue struct {
	ID            int    `json:"id"`
	SubcategoryID int    `json:"subcategory_id"`
	Name          string `json:"name"`
	Abbreviation  string `json:"abbreviation"`
	VenueType     string `json:"venue_type"`
	SortOrder     int    `json:"sort_order"`
}

// GetAcademicFields returns all fields ordered by sort_order, then name.
func GetAcademicFields() ([]AcademicField, error) {
	rows, err := DB.Query(`SELECT id, name, sort_order FROM academic_fields ORDER BY sort_order, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AcademicField
	for rows.Next() {
		var f AcademicField
		if err := rows.Scan(&f.ID, &f.Name, &f.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if out == nil {
		out = []AcademicField{}
	}
	return out, rows.Err()
}

// GetSubcategoriesForField returns subcategories for a given field.
func GetSubcategoriesForField(fieldID int) ([]AcademicSubcategory, error) {
	rows, err := DB.Query(
		`SELECT id, field_id, name, sort_order FROM academic_subcategories
		 WHERE field_id = $1 ORDER BY sort_order, name`, fieldID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AcademicSubcategory
	for rows.Next() {
		var s AcademicSubcategory
		if err := rows.Scan(&s.ID, &s.FieldID, &s.Name, &s.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if out == nil {
		out = []AcademicSubcategory{}
	}
	return out, rows.Err()
}

// GetVenuesByIDs returns venues for a given list of IDs.
func GetVenuesByIDs(ids []int) ([]AcademicVenue, error) {
	if len(ids) == 0 {
		return []AcademicVenue{}, nil
	}
	idArgs := make([]interface{}, len(ids))
	placeholders := make([]string, len(ids))
	for i, id := range ids {
		idArgs[i] = id
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}
	query := fmt.Sprintf(
		`SELECT id, subcategory_id, name, abbreviation, venue_type, sort_order
		 FROM academic_venues WHERE id IN (%s) ORDER BY sort_order, name`,
		strings.Join(placeholders, ","),
	)
	rows, err := DB.Query(query, idArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AcademicVenue
	for rows.Next() {
		var v AcademicVenue
		if err := rows.Scan(&v.ID, &v.SubcategoryID, &v.Name, &v.Abbreviation, &v.VenueType, &v.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if out == nil {
		out = []AcademicVenue{}
	}
	return out, rows.Err()
}

// GetVenuesForSubcategory returns venues for a given subcategory.
func GetVenuesForSubcategory(subcategoryID int) ([]AcademicVenue, error) {
	rows, err := DB.Query(
		`SELECT id, subcategory_id, name, abbreviation, venue_type, sort_order
		 FROM academic_venues WHERE subcategory_id = $1 ORDER BY sort_order, name`, subcategoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AcademicVenue
	for rows.Next() {
		var v AcademicVenue
		if err := rows.Scan(&v.ID, &v.SubcategoryID, &v.Name, &v.Abbreviation, &v.VenueType, &v.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if out == nil {
		out = []AcademicVenue{}
	}
	return out, rows.Err()
}
