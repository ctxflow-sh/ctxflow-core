// Package timekey turns a time into a small integer key, for example a seed that changes at a fixed pace.
package timekey

import "time"

// Minute is the number of whole minutes since the Unix epoch at t: the seed that slicesx.Rotate takes for a sweep
// that runs once an hour (it changes every minute, so each run starts at another item).
func Minute(t time.Time) int64 { return t.Unix() / 60 }
