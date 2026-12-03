package db

// CreateField inserts a new academic field and returns it.
func CreateField(name string, sortOrder int) (*AcademicField, error) {
	var f AcademicField
	err := DB.QueryRow(
		`INSERT INTO academic_fields (name, sort_order) VALUES ($1, $2)
		 RETURNING id, name, sort_order`, name, sortOrder,
	).Scan(&f.ID, &f.Name, &f.SortOrder)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// UpdateField updates name and sort_order for the given field.
func UpdateField(id int, name string, sortOrder int) error {
	_, err := DB.Exec(
		`UPDATE academic_fields SET name = $1, sort_order = $2 WHERE id = $3`,
		name, sortOrder, id)
	return err
}

// DeleteField deletes a field (cascades to subcategories and venues).
func DeleteField(id int) error {
	_, err := DB.Exec(`DELETE FROM academic_fields WHERE id = $1`, id)
	return err
}

// CreateSubcategory inserts a new subcategory under the given field.
func CreateSubcategory(fieldID int, name string, sortOrder int) (*AcademicSubcategory, error) {
	var s AcademicSubcategory
	err := DB.QueryRow(
		`INSERT INTO academic_subcategories (field_id, name, sort_order) VALUES ($1, $2, $3)
		 RETURNING id, field_id, name, sort_order`, fieldID, name, sortOrder,
	).Scan(&s.ID, &s.FieldID, &s.Name, &s.SortOrder)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// UpdateSubcategory updates name and sort_order for the given subcategory.
func UpdateSubcategory(id int, name string, sortOrder int) error {
	_, err := DB.Exec(
		`UPDATE academic_subcategories SET name = $1, sort_order = $2 WHERE id = $3`,
		name, sortOrder, id)
	return err
}

// DeleteSubcategory deletes a subcategory (cascades to venues).
func DeleteSubcategory(id int) error {
	_, err := DB.Exec(`DELETE FROM academic_subcategories WHERE id = $1`, id)
	return err
}

// CreateVenue inserts a new venue under the given subcategory.
func CreateVenue(subcategoryID int, name, abbreviation, venueType string, sortOrder int) (*AcademicVenue, error) {
	var v AcademicVenue
	err := DB.QueryRow(
		`INSERT INTO academic_venues (subcategory_id, name, abbreviation, venue_type, sort_order)
		 VALUES ($1, $2, $3, $4, $5)
		 RETURNING id, subcategory_id, name, abbreviation, venue_type, sort_order`,
		subcategoryID, name, abbreviation, venueType, sortOrder,
	).Scan(&v.ID, &v.SubcategoryID, &v.Name, &v.Abbreviation, &v.VenueType, &v.SortOrder)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// UpdateVenue updates a venue's fields.
func UpdateVenue(id int, name, abbreviation, venueType string, sortOrder int) error {
	_, err := DB.Exec(
		`UPDATE academic_venues SET name = $1, abbreviation = $2, venue_type = $3, sort_order = $4
		 WHERE id = $5`, name, abbreviation, venueType, sortOrder, id)
	return err
}

// DeleteVenue deletes a venue.
func DeleteVenue(id int) error {
	_, err := DB.Exec(`DELETE FROM academic_venues WHERE id = $1`, id)
	return err
}
