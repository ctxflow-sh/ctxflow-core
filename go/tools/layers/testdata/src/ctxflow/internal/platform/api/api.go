// Package api may import huma and reflect.
package api

import (
	"reflect"

	"github.com/danielgtaylor/huma/v2"
)

var _ huma.API
var _ = reflect.TypeOf
