package user

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/middleware"
)

func getUserProfileHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	profile, err := db.GetUserProfile(u.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load profile"})
		return
	}
	c.JSON(http.StatusOK, profile)
}

func putUserProfileHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	var p db.UserProfile
	if err := c.ShouldBindJSON(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if len(p.DisplayName) > 120 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "display_name too long"})
		return
	}
	if len(p.Institution) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "institution too long"})
		return
	}
	// The third-party opt-outs are not this endpoint's to write, even though
	// they ride along in the same row and the same struct. A profile form that
	// was opened before a privacy switch was flipped would otherwise put the
	// stale value back on save. PATCH /integrations owns them.
	if current, err := db.GetIntegrationPrefsStruct(u.Email); err == nil {
		p.DisableOpenCitations = current.DisableOpenCitations
		p.DisableDBLP = current.DisableDBLP
		p.DisableCrossref = current.DisableCrossref
		p.DisableOpenAlex = current.DisableOpenAlex
	}
	if err := db.SetUserProfile(u.Email, &p); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save profile"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// RegisterTaxonomyRoutes registers read-only taxonomy endpoints.
// These are mounted under /api/taxonomy (auth + approved required).
func RegisterTaxonomyRoutes(r *gin.RouterGroup) {
	r.GET("/fields", func(c *gin.Context) {
		fields, err := db.GetAcademicFields()
		if err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load fields"})
			return
		}
		c.JSON(http.StatusOK, fields)
	})

	r.GET("/fields/:id/subcategories", func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
			return
		}
		subs, err := db.GetSubcategoriesForField(id)
		if err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load subcategories"})
			return
		}
		c.JSON(http.StatusOK, subs)
	})

	r.GET("/subcategories/:id/venues", func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
			return
		}
		venues, err := db.GetVenuesForSubcategory(id)
		if err != nil {
			_ = c.Error(err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load venues"})
			return
		}
		c.JSON(http.StatusOK, venues)
	})
}

// integrationPatch is a partial update of the third-party opt-out flags.
// Every field is a pointer so an omitted flag is left alone: the settings page
// sends one switch at a time, and a struct of plain bools would silently
// re-enable the other three.
type integrationPatch struct {
	DisableOpenCitations *bool `json:"disable_opencitations"`
	DisableDBLP          *bool `json:"disable_dblp"`
	DisableCrossref      *bool `json:"disable_crossref"`
	DisableOpenAlex      *bool `json:"disable_openalex"`
	// DisableResearchOpenAlex keeps answers' research inside the library.
	DisableResearchOpenAlex *bool `json:"disable_research_openalex"`
}

func getIntegrationsHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	prefs, err := db.GetIntegrationPrefsStruct(u.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load integration settings"})
		return
	}
	c.JSON(http.StatusOK, prefs)
}

// patchIntegrationsHandler flips one or more third-party opt-outs.
//
// Separate from PUT /profile because that endpoint completes onboarding as a
// side effect of every write. Turning off Crossref is not a statement that you
// have filled in your academic field.
func patchIntegrationsHandler(c *gin.Context) {
	u := middleware.GetUser(c)
	if u == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "not authenticated"})
		return
	}
	var patch integrationPatch
	if err := c.ShouldBindJSON(&patch); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	current, err := db.GetIntegrationPrefsStruct(u.Email)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load integration settings"})
		return
	}
	if patch.DisableOpenCitations != nil {
		current.DisableOpenCitations = *patch.DisableOpenCitations
	}
	if patch.DisableDBLP != nil {
		current.DisableDBLP = *patch.DisableDBLP
	}
	if patch.DisableCrossref != nil {
		current.DisableCrossref = *patch.DisableCrossref
	}
	if patch.DisableOpenAlex != nil {
		current.DisableOpenAlex = *patch.DisableOpenAlex
	}
	if patch.DisableResearchOpenAlex != nil {
		current.DisableResearchOpenAlex = *patch.DisableResearchOpenAlex
	}
	if err := db.SetIntegrationPrefs(u.Email, current); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to save integration settings"})
		return
	}
	c.JSON(http.StatusOK, current)
}
