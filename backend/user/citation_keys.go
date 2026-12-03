package user

import (
	"errors"

	"github.com/Jumpst3r/amberglow/backend/bibgen"
	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// maxKeyCandidates bounds the search for a free key: "smith2020" through
// "smith2020zz" and beyond. A library that exhausts it keeps the computed key
// for that export and tries again next time.
const maxKeyCandidates = 1000

// AssignCitationKeys fixes a citation key for every document that has none
// yet, so the key a user first sees is the one every later export uses, even
// after the title, authors or cached upstream entry change.
//
// Only the requester's own documents are assigned: a collaborator exporting a
// shared paper gets the computed key without writing to the owner's row. The
// key starts from what bibgen would compute (an imported entry's key, or
// author-year-word) and takes the first variant not already used in the
// owner's library. Failures are logged and leave the document on its computed
// key: an export never fails over a key.
func AssignCitationKeys(requester string, docs []db.Document) {
	var inUse map[string]bool
	for i := range docs {
		d := &docs[i]
		if d.CitationKey != "" || d.UserID == "" || d.UserID != requester {
			continue
		}
		if inUse == nil {
			var err error
			if inUse, err = db.CitationKeysInUse(requester); err != nil {
				logging.Errorf("AssignCitationKeys: keys in use for %s: %v", requester, err)
				return
			}
		}
		base := bibgen.FromDocument(*d).Key
		for n := 0; n < maxKeyCandidates; n++ {
			candidate := bibgen.KeyWithSuffix(base, n)
			if inUse[candidate] {
				continue
			}
			got, err := db.ClaimCitationKey(d.ID, requester, candidate)
			if errors.Is(err, db.ErrCitationKeyTaken) {
				inUse[candidate] = true
				continue
			}
			if err != nil {
				logging.Errorf("AssignCitationKeys: claim %q for doc %s: %v", candidate, d.ID, err)
				break
			}
			d.CitationKey = got
			inUse[got] = true
			break
		}
	}
}
