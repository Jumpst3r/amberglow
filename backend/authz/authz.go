// Package authz holds the access-control rules for documents and collections,
// separated from the database lookups that feed them.
//
// The rules used to live inline in the handlers, interleaved with queries, so
// they could not be tested without a database and in practice were not tested
// at all. Keeping the decision pure means every branch — owner, admin,
// collaborator with read, collaborator with write, stranger — is covered by an
// ordinary table test.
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

// CanWrite reports whether the access level permits writing shared content.
func (a Access) CanWrite() bool { return a == Write || a == Owner }

// CanAdminister reports whether the access level permits destructive actions
// on the resource itself — deleting it, or changing who else can see it.
// Collaborators never qualify, however wide their write permission.
func (a Access) CanAdminister() bool { return a == Owner }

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
	// holds on the document's own collection or on any collection above it.
	// Resolving that walk is the database's job (db.EffectiveMemberPermission):
	// the rules here take the answer as a fact so they stay testable without
	// one.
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

// CollectionFacts describes one collection and the caller's membership in it.
// MemberPermission carries the same ancestor-resolved meaning it has in
// DocumentFacts: a membership on a parent counts here too.
type CollectionFacts struct {
	OwnerID          string
	MemberPermission string
}

// CollectionAccess resolves what a subject may do with a collection. Note that
// membership never confers CanAdminister: a collaborator with write access can
// annotate the collection's papers but cannot rename, delete, or re-share it.
func CollectionAccess(s Subject, f CollectionFacts) Access {
	if s.UserID == "" {
		return None
	}
	if f.OwnerID != "" && s.UserID == f.OwnerID {
		return Owner
	}
	if s.IsAdmin {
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
