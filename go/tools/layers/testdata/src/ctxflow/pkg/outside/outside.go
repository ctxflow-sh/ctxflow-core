// Package outside is not under internal/ or cmd/: the rules still apply.
package outside

import (
	"reflect"   // want `import "reflect": reflect is only for`
	. "strings" // want `dot imports hide where a name comes from`

	"github.com/danielgtaylor/huma/v2" // want `huma and chi are only for internal/platform/api`
)

var _ huma.API
var _ = reflect.TypeOf

var _ = ToUpper
