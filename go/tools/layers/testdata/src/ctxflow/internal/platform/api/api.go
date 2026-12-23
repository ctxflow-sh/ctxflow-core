// Package api may import huma and reflect.
package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

var _ huma.API
var _ = reflect.TypeOf

func dynamic(v reflect.Value, t reflect.Type) {
	_ = v.MethodByName("X")    // want `reflect MethodByName calls code chosen at run time`
	_ = v.Call(nil)            // want `reflect Call calls code chosen at run time`
	_, _ = t.MethodByName("X") // want `reflect MethodByName calls code chosen at run time`
	_ = v.Kind()
}

// API is the stub of the API registry.
type API struct{}

// Register, RegisterWire and Raw are the stubs of the route registrations.
func Register(a *API, id string)     {}
func RegisterWire(a *API, id string) {}
func Raw(a *API, path string)        {}
