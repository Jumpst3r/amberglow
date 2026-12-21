package auth

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jumpst3r/amberglow/backend/db"
)

func TestPasswordFingerprintMatches(t *testing.T) {
	a, b := []byte("digest-a"), []byte("digest-b")
	fp, err := newPasswordFingerprint(a)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := passwordFingerprintMatches(fp, a); !ok || err != nil {
		t.Errorf("own digest: %v %v", ok, err)
	}
	if ok, _ := passwordFingerprintMatches(fp, b); ok {
		t.Error("another digest matched")
	}
	if again, _ := newPasswordFingerprint(a); again == fp {
		t.Error("two fingerprints of one password share their salt")
	}
	for _, bad := range []string{"", "x", "pbkdf2-sha256$0$AA$AA", "pbkdf2-sha256$99999999999$AA$AA", "md5$1$AA$AA"} {
		if ok, err := passwordFingerprintMatches(bad, a); ok || err == nil {
			t.Errorf("%q: %v %v; want an error", bad, ok, err)
		}
	}
}

// A restart with a new password ends every session and deletes the keys and
// links the old one could have issued; a restart with the same password, or
// the first start that stores a fingerprint, revokes nothing.
func TestPasswordChangeRevokesOwnerCredentials(t *testing.T) {
	e := newFlowEnv(t)
	providers = nil
	t.Cleanup(func() { passwordDigest = nil; currentPasswordFingerprint = "" })
	e.track(OwnerID)
	_ = db.DeleteUserAccount(OwnerID)

	start := func(pw string) {
		t.Helper()
		t.Setenv("AMBERGLOW_PASSWORD", pw)
		providers = nil
		initPassword()
		revokeOnPasswordChange()
	}
	start("s3cret")
	b := newBrowser()
	if w := e.post(b, "/api/auth/password", `{"password":"s3cret"}`); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	if fp, _ := db.PasswordFingerprint(OwnerID); fp == "" {
		t.Fatal("first sign-in stored no fingerprint")
	}
	version, _ := db.GetTokenVersion(OwnerID)
	keyHash := "rotation-test-" + uuid.NewString()
	if err := db.InsertExtensionToken(uuid.NewString(), OwnerID, keyHash, "k", nil, time.Now().Add(time.Hour), version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReplaceBibFeed(uuid.NewString(), OwnerID, db.FeedScope{}, "rotation-feed-"+uuid.NewString()); err != nil {
		t.Fatal(err)
	}

	// Same password: nothing changes.
	start("s3cret")
	if got := e.me(b); got != OwnerID {
		t.Fatalf("after a restart with the same password: signed in as %q", got)
	}
	if tok, _ := db.LookupExtensionTokenIfExists(keyHash); tok == nil {
		t.Fatal("a restart with the same password revoked the extension key")
	}

	// New password: the session, the key and the feed are gone.
	start("n3w-secret")
	if got := e.me(b); got != "" {
		t.Errorf("after a password change: still signed in as %q", got)
	}
	if tok, _ := db.LookupExtensionTokenIfExists(keyHash); tok != nil {
		t.Error("the extension key survived a password change")
	}
	if f, _ := db.GetBibFeed(OwnerID, db.FeedScope{}); f != nil {
		t.Error("the bibliography feed survived a password change")
	}
	// And the new password is now the one on record.
	b2 := newBrowser()
	if w := e.post(b2, "/api/auth/password", `{"password":"n3w-secret"}`); w.Code != http.StatusOK {
		t.Fatalf("sign-in with the new password: %d %s", w.Code, w.Body)
	}
	start("n3w-secret")
	if got := e.me(b2); got != OwnerID {
		t.Errorf("restart with the new password signed out %q", got)
	}
}

// An install upgraded to fingerprints has none stored: its first start
// stores one and signs no one out.
func TestPasswordFingerprintFirstStoreRevokesNothing(t *testing.T) {
	e := newFlowEnv(t)
	providers = nil
	t.Cleanup(func() { passwordDigest = nil; currentPasswordFingerprint = "" })
	e.track(OwnerID)
	_ = db.DeleteUserAccount(OwnerID)
	t.Setenv("AMBERGLOW_PASSWORD", "s3cret")
	initPassword()
	b := newBrowser()
	if w := e.post(b, "/api/auth/password", `{"password":"s3cret"}`); w.Code != http.StatusOK {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	if fp, _ := db.PasswordFingerprint(OwnerID); fp != "" {
		t.Fatal("a fingerprint was stored without one made at startup")
	}
	providers = nil
	revokeOnPasswordChange()
	if fp, _ := db.PasswordFingerprint(OwnerID); fp == "" {
		t.Fatal("startup stored no fingerprint")
	}
	if got := e.me(b); got != OwnerID {
		t.Errorf("the first fingerprint signed out %q", got)
	}
}
