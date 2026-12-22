package user

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

const deleteAccountKey = "u_deleteaccounttest"

// requestDelete sends DELETE /account as the test account and reports the
// answer and whether the account is still there.
func requestDelete(t *testing.T, body string) (status int, answer string, exists bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.DELETE("/account", func(c *gin.Context) {
		c.Set("user", &middleware.UserClaims{Email: deleteAccountKey, Name: "Ada  Lovelace"})
		deleteAccountHandler(c)
	})
	req := httptest.NewRequest(http.MethodDelete, "/account", nil)
	if body != "" {
		req = httptest.NewRequest(http.MethodDelete, "/account", strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if err := db.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM users WHERE user_id = $1)`, deleteAccountKey).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return w.Code, w.Body.String(), exists
}

func seedDeleteAccount(t *testing.T, email string) {
	t.Helper()
	if _, err := db.DB.Exec(`
		INSERT INTO users (user_id, username, email, email_verified) VALUES ($1, 'Ada Lovelace', $2, $2 <> '')
		ON CONFLICT (user_id) DO UPDATE SET email = $2, email_verified = $2 <> ''`, deleteAccountKey, email); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.DB.Exec(`DELETE FROM users WHERE user_id = $1`, deleteAccountKey) })
}

func TestDeleteAccountTakesWhatNamesTheAccount(t *testing.T) {
	requireTestDB(t)
	for name, body := range map[string]string{
		"email":                `{"confirm":"ada@example.com"}`,
		"email in other case":  `{"confirm":"  Ada@Example.COM "}`,
		"account key":          `{"confirm":"` + deleteAccountKey + `"}`,
		"name as displayed":    `{"confirm":"Ada Lovelace"}`,
		"client from before":   ``,
		"no confirmation sent": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			seedDeleteAccount(t, "ada@example.com")
			if status, answer, exists := requestDelete(t, body); status != http.StatusOK || exists {
				t.Errorf("status %d, account still there %v: %s", status, exists, answer)
			}
		})
	}
}

func TestDeleteAccountRefusesAnythingElse(t *testing.T) {
	requireTestDB(t)
	for name, tc := range map[string]struct{ email, body, code string }{
		"another address":         {"ada@example.com", `{"confirm":"grace@example.com"}`, "confirmation_mismatch"},
		"nothing typed":           {"ada@example.com", `{"confirm":"  "}`, "confirmation_mismatch"},
		"nothing, with no email":  {"", `{"confirm":""}`, "confirmation_mismatch"},
		"an unreadable body":      {"ada@example.com", `{"confirm":`, "could not be read"},
		"a confirmation not text": {"ada@example.com", `{"confirm":true}`, "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			seedDeleteAccount(t, tc.email)
			status, answer, exists := requestDelete(t, tc.body)
			if status != http.StatusBadRequest || !exists {
				t.Errorf("status %d, account still there %v", status, exists)
			}
			if !strings.Contains(answer, tc.code) {
				t.Errorf("answer %s, want %q", answer, tc.code)
			}
		})
	}
}
