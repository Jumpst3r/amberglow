// Package ext is how a deployment adds to the open-source core without
// editing it. Code that only one deployment runs (the hosted service's admin
// console, cloud-provider integrations) lives in files of its own and
// registers here from an init function; the core calls the hooks at fixed
// points and behaves sensibly when none are registered.
//
// In this repository those files are backend/hosted/... and cmd/*/hosted.go.
package ext

import "github.com/gin-gonic/gin"

// API is what an API-server extension gets to work with.
type API struct {
	// Group is the /api route group. Extensions add their own subgroups and
	// apply whatever middleware they need.
	Group *gin.RouterGroup
	// Stop is closed when the server starts shutting down; background loops
	// started from a hook should return when it is.
	Stop <-chan struct{}
}

var apiHooks []func(API)

// OnAPI registers f to run once while the API server is being set up, after
// the core routes are in place and before it starts serving.
func OnAPI(f func(API)) { apiHooks = append(apiHooks, f) }

// RunAPI calls every hook registered with OnAPI, in registration order.
func RunAPI(a API) {
	for _, f := range apiHooks {
		f(a)
	}
}
