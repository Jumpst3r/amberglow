// Package authz holds the access-control rules for documents, separated from
// the database lookups that feed them so every branch (owner, admin,
// collaborator with read or write, stranger) is covered by a plain table test.
package authz

// Access is what a user may do with a document or collection.
type Access string

const (
	// None means the caller may not know the resource exists. Handlers render
	// it as 404 rather than 403, so a probe cannot enumerate other people's
	// document IDs.
	None Access = ""
	// Read allows viewing the document, its metadata, notes and highlights.
	Read Access = "read"
	// Write additionally allows editing shared annotations.
	Write Access = "write"
	// Owner is the document's uploader: full control, including deletion.
	Owner Access = "owner"
)

// CanRead reports whether the access level permits reading.
func (a Access) CanRead() bool { return a != None }

// Subject is the caller, reduced to what the rules actually depend on.
type Subject struct {
	// UserID is the caller's identity, matched against document ownership.
	UserID string
	// IsAdmin is the deployment-level admin flag, resolved per request from
	// ADMIN_USERS rather than from the JWT.
	IsAdmin bool
}

// DocumentFacts is everything the rules need to know about one document and
// the caller's relationship to it. Nil pointers mean "no such thing": a
// document in no collection, or a caller who is not a member of one.
type DocumentFacts struct {
	// OwnerID is the document's uploader.
	OwnerID string
	// CollectionOwnerID is the owner of the collection the document sits in,
	// empty when the document is uncategorized.
	CollectionOwnerID string
	// MemberPermission is the caller's effective membership in that
	// collection — "read", "write", or empty when they are not a member.
	//
	// Collections nest, and a share on a parent grants the same permission on
	// everything below it, so this is the strongest membership the caller
	// holds on the document's own collection or any collection above it, as
	// resolved by db.EffectiveMemberPermission.
	MemberPermission string
}

// DocumentAccess resolves what a subject may do with a document.
//
// Precedence, strongest first:
//
//  1. The uploader owns it.
//  2. A deployment admin has owner-equivalent access, for support and for the
//     admin console's library management.
//  3. The owner of the collection it was shared into owns it too — accepting
//     a share into your own collection does not surrender control of it.
//  4. A member of that collection gets whatever their membership grants.
//  5. Everyone else gets nothing, and is told the document does not exist.
func DocumentAccess(s Subject, f DocumentFacts) Access {
	if s.UserID == "" {
		return None
	}
	if f.OwnerID != "" && s.UserID == f.OwnerID {
		return Owner
	}
	if s.IsAdmin {
		return Owner
	}
	if f.CollectionOwnerID != "" && s.UserID == f.CollectionOwnerID {
		return Owner
	}
	switch f.MemberPermission {
	case "write":
		return Write
	case "read":
		return Read
	}
	return None
}
