package db

// WorkFieldsByType lists, per item type, the citation facts the Details tab
// asks for about a work that is not a paper: document columns ("publisher",
// "number", "venue", …) and work fields (CSL variables kept in csl_fields,
// see WorkFieldKeys), in the order shown. The metadata extractor keeps only
// the facts a type has. The frontend holds the same table, with labels, in
// frontend/src/lib/workFields.json; TestWorkFieldsMatchFrontend keeps the two
// in step.
var WorkFieldsByType = map[string][]string{
	"thesis":              {"publisher", "genre", "publisher-place", "pub_date"},
	"report":              {"publisher", "number", "genre", "version", "publisher-place", "pub_date", "source_url", "access_date"},
	"standard":            {"publisher", "number", "version", "pub_date", "source_url", "access_date"},
	"presentation":        {"event-title", "event-place", "pub_date", "source_url"},
	"manuscript":          {"genre", "publisher-place", "pub_date", "source_url"},
	"magazineArticle":     {"venue", "volume", "number", "pages", "pub_date", "source_url", "access_date"},
	"newspaperArticle":    {"venue", "pages", "publisher-place", "pub_date", "source_url", "access_date"},
	"patent":              {"number", "publisher", "pub_date", "source_url"},
	"document":            {"publisher", "publisher-place", "version", "pub_date", "source_url", "access_date"},
	"book":                {"collection-title", "publisher", "publisher-place", "edition", "ISBN", "pub_date"},
	"bookSection":         {"venue", "pages", "publisher", "publisher-place", "edition", "ISBN", "pub_date"},
	"dataset":             {"publisher", "version", "pub_date", "source_url", "access_date"},
	"computerProgram":     {"publisher", "version", "pub_date", "source_url", "access_date"},
	"videoRecording":      {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"podcast":             {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"audioRecording":      {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"film":                {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"tvBroadcast":         {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"radioBroadcast":      {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"email":               {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"instantMessage":      {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"interview":           {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"artwork":             {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"map":                 {"publisher", "medium", "pub_date", "source_url", "access_date"},
	"letter":              {"publisher-place", "pub_date"},
	"encyclopediaArticle": {"venue", "pages", "publisher", "publisher-place", "edition", "ISBN", "pub_date"},
	"dictionaryEntry":     {"venue", "pages", "publisher", "publisher-place", "edition", "ISBN", "pub_date"},
}

// TypeHasField reports whether the Details tab asks a work of this type for
// the field (a column name or a work-field key).
func TypeHasField(itemType, field string) bool {
	for _, f := range WorkFieldsByType[itemType] {
		if f == field {
			return true
		}
	}
	return false
}
