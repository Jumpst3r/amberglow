package db

import (
	"database/sql"

	"github.com/lib/pq"
)

// UserProfile holds extended profile data stored in user_preferences.
type UserProfile struct {
	DisplayName          string `json:"display_name"`
	Institution          string `json:"institution"`
	AcademicFieldID      *int   `json:"academic_field_id"`
	FieldSubcategoryID   *int   `json:"field_subcategory_id"`
	FollowedVenueIDs     []int  `json:"followed_venue_ids"`
	OnboardingCompleted  bool   `json:"onboarding_completed"`
	DisableOpenCitations bool   `json:"disable_opencitations"`
	DisableDBLP          bool   `json:"disable_dblp"`
	DisableCrossref      bool   `json:"disable_crossref"`
	DisableOpenAlex      bool   `json:"disable_openalex"`
	// DisableResearchOpenAlex is read here for the account export; only
	// SetIntegrationPrefs writes it.
	DisableResearchOpenAlex bool `json:"disable_research_openalex"`
}

// GetUserProfile returns the profile for userID.
// Returns a zero-value profile (not an error) when no row exists yet.
func GetUserProfile(userID string) (*UserProfile, error) {
	var p UserProfile
	var fieldID sql.NullInt64
	var subcatID sql.NullInt64
	var venueIDs pq.Int64Array

	err := DB.QueryRow(`
		SELECT display_name, institution, academic_field_id, field_subcategory_id,
		       followed_venue_ids, onboarding_completed,
		       disable_opencitations, disable_dblp, disable_crossref, disable_openalex,
		       disable_research_openalex
		FROM user_preferences
		WHERE user_id = $1
	`, userID).Scan(
		&p.DisplayName, &p.Institution,
		&fieldID, &subcatID,
		&venueIDs, &p.OnboardingCompleted,
		&p.DisableOpenCitations, &p.DisableDBLP, &p.DisableCrossref, &p.DisableOpenAlex,
		&p.DisableResearchOpenAlex,
	)
	if err == sql.ErrNoRows {
		p.FollowedVenueIDs = []int{}
		return &p, nil
	}
	if err != nil {
		return nil, err
	}
	if fieldID.Valid {
		n := int(fieldID.Int64)
		p.AcademicFieldID = &n
	}
	if subcatID.Valid {
		n := int(subcatID.Int64)
		p.FieldSubcategoryID = &n
	}
	ids := make([]int, len(venueIDs))
	for i, v := range venueIDs {
		ids[i] = int(v)
	}
	p.FollowedVenueIDs = ids
	return &p, nil
}

// SetUserProfile upserts profile data for userID and marks onboarding_completed = true.
func SetUserProfile(userID string, p *UserProfile) error {
	venueArr := make(pq.Int64Array, len(p.FollowedVenueIDs))
	for i, v := range p.FollowedVenueIDs {
		venueArr[i] = int64(v)
	}
	_, err := DB.Exec(`
		INSERT INTO user_preferences
			(user_id, display_name, institution, academic_field_id, field_subcategory_id,
			 followed_venue_ids, onboarding_completed,
			 disable_opencitations, disable_dblp, disable_crossref, disable_openalex)
		VALUES ($1, $2, $3, $4, $5, $6, TRUE, $7, $8, $9, $10)
		ON CONFLICT (user_id) DO UPDATE SET
			display_name          = EXCLUDED.display_name,
			institution           = EXCLUDED.institution,
			academic_field_id     = EXCLUDED.academic_field_id,
			field_subcategory_id  = EXCLUDED.field_subcategory_id,
			followed_venue_ids    = EXCLUDED.followed_venue_ids,
			onboarding_completed  = TRUE,
			disable_opencitations = EXCLUDED.disable_opencitations,
			disable_dblp          = EXCLUDED.disable_dblp,
			disable_crossref      = EXCLUDED.disable_crossref,
			disable_openalex      = EXCLUDED.disable_openalex
	`, userID, p.DisplayName, p.Institution, intPtrToNull(p.AcademicFieldID),
		intPtrToNull(p.FieldSubcategoryID), venueArr,
		p.DisableOpenCitations, p.DisableDBLP, p.DisableCrossref, p.DisableOpenAlex)
	return err
}

// GetIntegrationPrefs returns the per-user opt-out flags for third-party
// metadata services. Missing rows yield all-false (everything enabled).
func GetIntegrationPrefs(userID string) (disableOpenCitations, disableDBLP, disableCrossref, disableOpenAlex bool, err error) {
	err = DB.QueryRow(`
		SELECT disable_opencitations, disable_dblp, disable_crossref, disable_openalex
		FROM user_preferences WHERE user_id = $1
	`, userID).Scan(&disableOpenCitations, &disableDBLP, &disableCrossref, &disableOpenAlex)
	if err == sql.ErrNoRows {
		return false, false, false, false, nil
	}
	return
}

// GetDisplayName returns the display_name for userID, falling back to the
// account's username, then to userID, if unset.
func GetDisplayName(userID string) string {
	var name string
	err := DB.QueryRow(`
		SELECT COALESCE(NULLIF(p.display_name, ''), NULLIF(u.username, ''), '')
		FROM users u
		LEFT JOIN user_preferences p ON p.user_id = u.user_id
		WHERE u.user_id = $1`, userID,
	).Scan(&name)
	if err != nil || name == "" {
		return userID
	}
	return name
}

func intPtrToNull(v *int) interface{} {
	if v == nil {
		return nil
	}
	return *v
}

// IntegrationPrefs holds the per-user opt-out flags for third-party metadata
// services, as their own value rather than four columns of the profile.
//
// They travel separately because they are a different kind of setting: the
// profile is something the reader fills in once during onboarding, while these
// are privacy switches they may flip at any time without ever having filled in
// a profile at all.
type IntegrationPrefs struct {
	DisableOpenCitations bool `json:"disable_opencitations"`
	DisableDBLP          bool `json:"disable_dblp"`
	DisableCrossref      bool `json:"disable_crossref"`
	DisableOpenAlex      bool `json:"disable_openalex"`
	// DisableResearchOpenAlex keeps answers from searching OpenAlex while
	// researching a question, with OpenAlex otherwise on for metadata.
	DisableResearchOpenAlex bool `json:"disable_research_openalex"`
}

// GetIntegrationPrefsStruct is GetIntegrationPrefs in the shape the API
// serves, with the research opt-out. Missing rows yield all-false.
func GetIntegrationPrefsStruct(userID string) (*IntegrationPrefs, error) {
	var p IntegrationPrefs
	err := DB.QueryRow(`
		SELECT disable_opencitations, disable_dblp, disable_crossref, disable_openalex, disable_research_openalex
		FROM user_preferences WHERE user_id = $1
	`, userID).Scan(&p.DisableOpenCitations, &p.DisableDBLP, &p.DisableCrossref, &p.DisableOpenAlex, &p.DisableResearchOpenAlex)
	if err == sql.ErrNoRows {
		return &IntegrationPrefs{}, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// ResearchMaySearchOpenAlex reports whether answers may search OpenAlex
// while researching for userID: OpenAlex on, and research's use of it not
// turned off. A missing row allows it, as for every integration.
func ResearchMaySearchOpenAlex(userID string) (bool, error) {
	p, err := GetIntegrationPrefsStruct(userID)
	if err != nil {
		return false, err
	}
	return !p.DisableOpenAlex && !p.DisableResearchOpenAlex, nil
}

// SetIntegrationPrefs writes only the opt-out flags.
//
// Deliberately not routed through SetUserProfile: that one marks
// onboarding_completed = TRUE, which would silence the profile nudge for an
// account that never filled one in. A row created here leaves every profile
// column at its default.
func SetIntegrationPrefs(userID string, p *IntegrationPrefs) error {
	_, err := DB.Exec(`
		INSERT INTO user_preferences
			(user_id, disable_opencitations, disable_dblp, disable_crossref, disable_openalex, disable_research_openalex)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE SET
			disable_opencitations     = EXCLUDED.disable_opencitations,
			disable_dblp              = EXCLUDED.disable_dblp,
			disable_crossref          = EXCLUDED.disable_crossref,
			disable_openalex          = EXCLUDED.disable_openalex,
			disable_research_openalex = EXCLUDED.disable_research_openalex
	`, userID, p.DisableOpenCitations, p.DisableDBLP, p.DisableCrossref, p.DisableOpenAlex, p.DisableResearchOpenAlex)
	return err
}
