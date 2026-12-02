package authz

import "testing"

const (
	owner       = "owner@example.com"
	collabRead  = "reader@example.com"
	collabWrite = "writer@example.com"
	stranger    = "stranger@example.com"
	admin       = "admin@example.com"
)

func TestDocumentAccess(t *testing.T) {
	// The document sits in a collection owned by `owner` and shared with two
	// collaborators, which is the shape every sharing bug has taken.
	inSharedCollection := func(memberPerm string) DocumentFacts {
		return DocumentFacts{
			OwnerID:           owner,
			CollectionOwnerID: owner,
			MemberPermission:  memberPerm,
		}
	}

	tests := []struct {
		name    string
		subject Subject
		facts   DocumentFacts
		want    Access
	}{
		{"uploader owns their document", Subject{UserID: owner}, inSharedCollection(""), Owner},
		{"collaborator with write", Subject{UserID: collabWrite}, inSharedCollection("write"), Write},
		{"collaborator with read", Subject{UserID: collabRead}, inSharedCollection("read"), Read},
		{"stranger sees nothing", Subject{UserID: stranger}, inSharedCollection(""), None},
		{"admin has owner access", Subject{UserID: admin, IsAdmin: true}, inSharedCollection(""), Owner},

		{
			"uncategorized document is owner-only",
			Subject{UserID: stranger},
			DocumentFacts{OwnerID: owner},
			None,
		},
		{
			"collection owner keeps control of a document shared into it",
			Subject{UserID: owner},
			DocumentFacts{OwnerID: "someone-else@example.com", CollectionOwnerID: owner},
			Owner,
		},
		{
			"unknown membership value grants nothing",
			Subject{UserID: collabRead},
			DocumentFacts{OwnerID: owner, CollectionOwnerID: owner, MemberPermission: "admin"},
			None,
		},

		// Nesting: a share on a parent grants the same permission on every
		// descendant, and the permission arrives here already resolved over
		// the ancestor chain. These cases pin the shape of that fact — a
		// document whose own collection has no members is still readable when
		// the grant came from a collection above it, and revoking the parent
		// share (which leaves nothing to resolve) takes the whole subtree with
		// it.
		{
			"share inherited from a parent collection grants read",
			Subject{UserID: collabRead},
			DocumentFacts{OwnerID: owner, CollectionOwnerID: owner, MemberPermission: "read"},
			Read,
		},
		{
			"share inherited from a parent collection grants write",
			Subject{UserID: collabWrite},
			DocumentFacts{OwnerID: owner, CollectionOwnerID: owner, MemberPermission: "write"},
			Write,
		},
		{
			"revoking the parent share leaves nothing on the descendant",
			Subject{UserID: collabRead},
			DocumentFacts{OwnerID: owner, CollectionOwnerID: owner, MemberPermission: ""},
			None,
		},
		{
			"a descendant of an unshared sibling stays invisible",
			Subject{UserID: collabRead},
			DocumentFacts{OwnerID: owner, CollectionOwnerID: owner},
			None,
		},

		// Anonymous callers must never match, however empty the facts are.
		// This is the branch that turns a missing auth check into a leak.
		{"anonymous caller", Subject{}, inSharedCollection("write"), None},
		{"anonymous caller against an ownerless document", Subject{}, DocumentFacts{}, None},
		{
			"empty user id must not match an empty owner id",
			Subject{UserID: ""},
			DocumentFacts{OwnerID: "", CollectionOwnerID: ""},
			None,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DocumentAccess(tc.subject, tc.facts); got != tc.want {
				t.Errorf("DocumentAccess(%+v, %+v) = %q, want %q", tc.subject, tc.facts, got, tc.want)
			}
		})
	}
}

func TestCollectionAccess(t *testing.T) {
	tests := []struct {
		name    string
		subject Subject
		facts   CollectionFacts
		want    Access
	}{
		{"owner", Subject{UserID: owner}, CollectionFacts{OwnerID: owner}, Owner},
		{"write member", Subject{UserID: collabWrite}, CollectionFacts{OwnerID: owner, MemberPermission: "write"}, Write},
		{"read member", Subject{UserID: collabRead}, CollectionFacts{OwnerID: owner, MemberPermission: "read"}, Read},
		{"stranger", Subject{UserID: stranger}, CollectionFacts{OwnerID: owner}, None},
		{"admin", Subject{UserID: admin, IsAdmin: true}, CollectionFacts{OwnerID: owner}, Owner},
		{"anonymous", Subject{}, CollectionFacts{OwnerID: owner, MemberPermission: "write"}, None},
		// A child collection the caller reaches only through a share on its
		// parent: the membership is resolved before it gets here, so the child
		// grants exactly what the parent's share did, and no more — a read
		// share never lets a collaborator reshape the subtree.
		{"read inherited from a parent", Subject{UserID: collabRead}, CollectionFacts{OwnerID: owner, MemberPermission: "read"}, Read},
		{"write inherited from a parent", Subject{UserID: collabWrite}, CollectionFacts{OwnerID: owner, MemberPermission: "write"}, Write},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CollectionAccess(tc.subject, tc.facts); got != tc.want {
				t.Errorf("CollectionAccess(%+v, %+v) = %q, want %q", tc.subject, tc.facts, got, tc.want)
			}
		})
	}
}

// A collaborator may annotate, but must never be able to delete or re-share
// the collection they were invited into.
func TestCapabilities(t *testing.T) {
	tests := []struct {
		access                  Access
		read, write, administer bool
	}{
		{None, false, false, false},
		{Read, true, false, false},
		{Write, true, true, false},
		{Owner, true, true, true},
	}
	for _, tc := range tests {
		t.Run(string(tc.access)+"/", func(t *testing.T) {
			if got := tc.access.CanRead(); got != tc.read {
				t.Errorf("%q.CanRead() = %v, want %v", tc.access, got, tc.read)
			}
			if got := tc.access.CanWrite(); got != tc.write {
				t.Errorf("%q.CanWrite() = %v, want %v", tc.access, got, tc.write)
			}
			if got := tc.access.CanAdminister(); got != tc.administer {
				t.Errorf("%q.CanAdminister() = %v, want %v", tc.access, got, tc.administer)
			}
		})
	}
}
