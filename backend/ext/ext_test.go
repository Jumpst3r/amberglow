package ext

import (
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRunAPICallsHooksInOrder(t *testing.T) {
	old := apiHooks
	defer func() { apiHooks = old }()
	apiHooks = nil

	var got []int
	OnAPI(func(API) { got = append(got, 1) })
	OnAPI(func(API) { got = append(got, 2) })
	RunAPI(API{})
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("hooks ran as %v, want [1 2]", got)
	}
}

func TestRunEngineCallsHooksInOrder(t *testing.T) {
	old := engineHooks
	defer func() { engineHooks = old }()
	engineHooks = nil

	var got []int
	OnEngine(func(*gin.Engine) { got = append(got, 1) })
	OnEngine(func(*gin.Engine) { got = append(got, 2) })
	RunEngine(gin.New())
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("hooks ran as %v, want [1 2]", got)
	}
}
