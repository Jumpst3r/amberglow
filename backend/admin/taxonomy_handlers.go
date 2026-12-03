package admin

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/Jumpst3r/amberglow/backend/db"
)

// RegisterTaxonomyRoutes mounts admin CRUD endpoints for the academic taxonomy.
// The router group must already have AdminRequired middleware applied.
func RegisterTaxonomyRoutes(r *gin.RouterGroup) {
	r.GET("/taxonomy/fields", listFieldsHandler)
	r.POST("/taxonomy/fields", createFieldHandler)
	r.PUT("/taxonomy/fields/:id", updateFieldHandler)
	r.DELETE("/taxonomy/fields/:id", deleteFieldHandler)

	r.GET("/taxonomy/fields/:id/subcategories", listSubcategoriesHandler)
	r.POST("/taxonomy/fields/:id/subcategories", createSubcategoryHandler)
	r.PUT("/taxonomy/subcategories/:id", updateSubcategoryHandler)
	r.DELETE("/taxonomy/subcategories/:id", deleteSubcategoryHandler)

	r.GET("/taxonomy/subcategories/:id/venues", listVenuesHandler)
	r.POST("/taxonomy/subcategories/:id/venues", createVenueHandler)
	r.PUT("/taxonomy/venues/:id", updateVenueHandler)
	r.DELETE("/taxonomy/venues/:id", deleteVenueHandler)
}

func listFieldsHandler(c *gin.Context) {
	fields, err := db.GetAcademicFields()
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list fields"})
		return
	}
	c.JSON(http.StatusOK, fields)
}

func createFieldHandler(c *gin.Context) {
	var body struct {
		Name      string `json:"name"`
		SortOrder int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}
	f, err := db.CreateField(body.Name, body.SortOrder)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create field"})
		return
	}
	c.JSON(http.StatusOK, f)
}

func updateFieldHandler(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var body struct {
		Name      string `json:"name"`
		SortOrder int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}
	if err := db.UpdateField(id, body.Name, body.SortOrder); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update field"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func deleteFieldHandler(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	if err := db.DeleteField(id); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete field"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func listSubcategoriesHandler(c *gin.Context) {
	fieldID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid field id"})
		return
	}
	subs, err := db.GetSubcategoriesForField(fieldID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list subcategories"})
		return
	}
	c.JSON(http.StatusOK, subs)
}

func createSubcategoryHandler(c *gin.Context) {
	fieldID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid field id"})
		return
	}
	var body struct {
		Name      string `json:"name"`
		SortOrder int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}
	s, err := db.CreateSubcategory(fieldID, body.Name, body.SortOrder)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create subcategory"})
		return
	}
	c.JSON(http.StatusOK, s)
}

func updateSubcategoryHandler(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var body struct {
		Name      string `json:"name"`
		SortOrder int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}
	if err := db.UpdateSubcategory(id, body.Name, body.SortOrder); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update subcategory"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func deleteSubcategoryHandler(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	if err := db.DeleteSubcategory(id); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete subcategory"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func listVenuesHandler(c *gin.Context) {
	subcatID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid subcategory id"})
		return
	}
	venues, err := db.GetVenuesForSubcategory(subcatID)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list venues"})
		return
	}
	c.JSON(http.StatusOK, venues)
}

func createVenueHandler(c *gin.Context) {
	subcatID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid subcategory id"})
		return
	}
	var body struct {
		Name         string `json:"name"`
		Abbreviation string `json:"abbreviation"`
		VenueType    string `json:"venue_type"`
		SortOrder    int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}
	if body.VenueType != "conference" && body.VenueType != "journal" {
		body.VenueType = "conference"
	}
	v, err := db.CreateVenue(subcatID, body.Name, body.Abbreviation, body.VenueType, body.SortOrder)
	if err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create venue"})
		return
	}
	c.JSON(http.StatusOK, v)
}

func updateVenueHandler(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var body struct {
		Name         string `json:"name"`
		Abbreviation string `json:"abbreviation"`
		VenueType    string `json:"venue_type"`
		SortOrder    int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
		return
	}
	if body.VenueType != "conference" && body.VenueType != "journal" {
		body.VenueType = "conference"
	}
	if err := db.UpdateVenue(id, body.Name, body.Abbreviation, body.VenueType, body.SortOrder); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update venue"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func deleteVenueHandler(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	if err := db.DeleteVenue(id); err != nil {
		_ = c.Error(err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete venue"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
