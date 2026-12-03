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

func TestCanRead(t *testing.T) {
	tests := []struct {
		access Access
		read   bool
	}{
		{None, false},
		{Read, true},
		{Write, true},
		{Owner, true},
	}
	for _, tc := range tests {
		t.Run(string(tc.access)+"/", func(t *testing.T) {
			if got := tc.access.CanRead(); got != tc.read {
				t.Errorf("%q.CanRead() = %v, want %v", tc.access, got, tc.read)
			}
		})
	}
}
