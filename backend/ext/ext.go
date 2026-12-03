// Package ext is how a deployment adds to the open-source core without
// editing it. Code that only one deployment runs (extra admin pages,
// cloud-provider integrations) lives in files of its own and registers here
// from an init function, typically in a file beside cmd/<binary>/main.go; the
// core calls the hooks at fixed points and behaves sensibly when none are
// registered.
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

var engineHooks []func(*gin.Engine)

// OnEngine registers f to run once on the API server's engine, after the
// recovery and request-logging middleware and before any other middleware or
// route. It is for middleware that must see every request first, such as a
// check that requests came through the deployment's edge proxy. f may refuse
// to start the server by logging a fatal error.
func OnEngine(f func(*gin.Engine)) { engineHooks = append(engineHooks, f) }

// RunEngine calls every hook registered with OnEngine, in registration order.
func RunEngine(r *gin.Engine) {
	for _, f := range engineHooks {
		f(r)
	}
}
