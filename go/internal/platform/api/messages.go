package api

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

var (
	reMinLength  = regexp.MustCompile(`^expected length >= (\d+)$`)
	reMaxLength  = regexp.MustCompile(`^expected length <= (\d+)$`)
	reMinItems   = regexp.MustCompile(`^expected array length >= (\d+)$`)
	reMaxItems   = regexp.MustCompile(`^expected array length <= (\d+)$`)
	reNumberBand = regexp.MustCompile(`^expected number (>=|<=|>|<) (.+)$`)
	reType       = regexp.MustCompile(`^expected (string|number|integer|boolean|array|object)$`)
	reOneOf      = regexp.MustCompile(`^expected value to be one of "(.*)"$`)
	reMissing    = regexp.MustCompile(`^required (\w+) parameter is missing$`)
)

// zodMessage words a huma validation message like the zod message that the contract promises, for
// the rules the SPA shows to users. A message it does not know stays as huma wrote it.
func (oc *opContext) zodMessage(d *huma.ErrorDetail) string {
	msg := d.Message
	kind, _, _ := strings.Cut(d.Location, ".")
	switch {
	case requiredProperty.MatchString(msg):
		path := append(pathOf(d.Location), requiredProperty.FindStringSubmatch(msg)[1])
		return missing(oc.typeAt(kind, path))
	case reMissing.MatchString(msg):
		return missing(oc.typeAt(kind, pathOf(d.Location)))
	case reMinLength.MatchString(msg):
		return "Too small: expected string to have >=" + reMinLength.FindStringSubmatch(msg)[1] + " characters"
	case reMaxLength.MatchString(msg):
		return "Too big: expected string to have <=" + reMaxLength.FindStringSubmatch(msg)[1] + " characters"
	case reMinItems.MatchString(msg):
		return "Too small: expected array to have >=" + reMinItems.FindStringSubmatch(msg)[1] + " items"
	case reMaxItems.MatchString(msg):
		return "Too big: expected array to have <=" + reMaxItems.FindStringSubmatch(msg)[1] + " items"
	case reNumberBand.MatchString(msg):
		m := reNumberBand.FindStringSubmatch(msg)
		if strings.HasPrefix(m[1], ">") {
			return "Too small: expected number to be " + m[1] + m[2]
		}
		return "Too big: expected number to be " + m[1] + m[2]
	case reType.MatchString(msg):
		return wrongType(reType.FindStringSubmatch(msg)[1], d.Value)
	case msg == "invalid integer" || msg == "invalid float":
		return "Invalid input: expected number, received string"
	case msg == "invalid boolean":
		return "Invalid input: expected boolean, received string"
	case msg == "expected string to be RFC 3339 date-time":
		return "Invalid ISO datetime"
	case reOneOf.MatchString(msg):
		options := strings.Split(reOneOf.FindStringSubmatch(msg)[1], ", ")
		return `Invalid option: expected one of "` + strings.Join(options, `"|"`) + `"`
	}
	return msg
}

func missing(jsonType string) string {
	if jsonType == "" {
		return "Invalid input"
	}
	if jsonType == huma.TypeInteger {
		jsonType = huma.TypeNumber
	}
	return "Invalid input: expected " + jsonType + ", received undefined"
}

func wrongType(expected string, value any) string {
	received := jsType(value)
	if expected == huma.TypeInteger {
		if received == huma.TypeNumber {
			return "Invalid input: expected int, received number"
		}
		expected = huma.TypeNumber
	}
	return fmt.Sprintf("Invalid input: expected %s, received %s", expected, received)
}
