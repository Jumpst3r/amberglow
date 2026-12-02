package admin

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/oafetch"
)

// setDocumentLicenseHandler records a paper's licence by hand, for one the
// lookups cannot settle: a paper with no DOI or source URL, or one whose
// licence the sources do not report. It is what keeps a public conversation
// link opening when its papers are known to be openly licensed, the About
// page's demo among them. Logged by auditMutations.
//
// Body: {"license": "cc-by", "license_url": "https://creativecommons.org/licenses/by/4.0/"}.
// license is a canonical id or anything oafetch.NormalizeLicense reads
// ("CC BY 4.0", a Creative Commons URL); "" clears it.
func setDocumentLicenseHandler(c *gin.Context) {
	var body struct {
		License    string `json:"license"`
		LicenseURL string `json:"license_url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	id := ""
	if raw := strings.TrimSpace(body.License); raw != "" {
		if oafetch.LicenseLabel(raw) != "" {
			id = raw
		} else {
			id = oafetch.NormalizeLicense(raw)
		}
		if id == oafetch.LicenseOther {
			c.JSON(http.StatusBadRequest, gin.H{"error": "unrecognised licence: use an id such as cc-by, cc-by-sa, cc0 or pd"})
			return
		}
		if body.LicenseURL == "" && strings.Contains(raw, "://") {
			body.LicenseURL = raw
		}
	}
	ok, err := db.SetDocumentLicenseByAdmin(c.Param("id"), id, strings.TrimSpace(body.LicenseURL))
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record licence"})
		return
	}
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "document not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":                 c.Param("id"),
		"license":            id,
		"license_label":      oafetch.LicenseLabel(id),
		"license_permissive": oafetch.Permissive(id),
	})
}
