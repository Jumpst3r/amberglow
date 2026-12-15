package admin

import (
	"context"
	"net/http"

	"github.com/Jumpst3r/amberglow/backend/modelcheck"
	"github.com/gin-gonic/gin"
)

// modelStatusHandler returns the latest startup model check (see package
// modelcheck): {ok, checked_at, problems: [{component, message}]}.
func modelStatusHandler(c *gin.Context) {
	c.JSON(http.StatusOK, modelcheck.Current())
}

// modelStatusCheckHandler runs the model check now and returns its outcome.
// It can take a while (a model server loading a model); the check carries on
// if the admin navigates away, so its result is still stored.
func modelStatusCheckHandler(c *gin.Context) {
	c.JSON(http.StatusOK, modelcheck.RecheckNow(context.WithoutCancel(c.Request.Context())))
}

// modelRuntimeHandler returns what a local Ollama has loaded and how fast
// answers have been generating (modelcheck.Runtime): {ollama: false} for any
// other chat API.
func modelRuntimeHandler(c *gin.Context) {
	c.JSON(http.StatusOK, modelcheck.CurrentRuntime(c.Request.Context()))
}
