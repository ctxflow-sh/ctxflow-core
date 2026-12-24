// Package slicesx has generic helpers over slices and maps that know nothing of the domain.
package slicesx

import "time"

// NonNil returns s, or an empty slice when s is nil, so that it encodes as [] and not as null.
func NonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Map applies convert to every element of in, in order.
func Map[From, To any](in []From, convert func(From) To) []To {
	out := make([]To, len(in))
	for i, v := range in {
		out[i] = convert(v)
	}
	return out
}

// MapErr applies convert to every element of in, in order, and stops at the first error.
func MapErr[From, To any](in []From, convert func(From) (To, error)) ([]To, error) {
	out := make([]To, 0, len(in))
	for _, v := range in {
		c, err := convert(v)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// EachRef calls f with a pointer to every element of rows, so that f can change it in place.
func EachRef[T any](rows []T, f func(*T)) {
	for i := range rows {
		f(&rows[i])
	}
}

// Distinct returns the keys of items without repeats, in order of first appearance.
func Distinct[T any](items []T, key func(T) string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, it := range items {
		if k := key(it); !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// Filter returns the elements of list for which keep is true, in order, in a new slice.
func Filter[T any](list []T, keep func(T) bool) []T {
	out := make([]T, 0, len(list))
	for _, v := range list {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// ByKey maps each key to a value, in order. build receives the entry of rows for the key, or nil when there is none.
func ByKey[K comparable, R, U any](keys []K, rows map[K]R, build func(key K, row *R) U) []U {
	out := []U{}
	for _, k := range keys {
		if r, ok := rows[k]; ok {
			out = append(out, build(k, &r))
		} else {
			out = append(out, build(k, nil))
		}
	}
	return out
}

// Rotate returns list starting at position k mod len(list), the order of the rest kept, so each element leads in turn
// (k is usually the minute of a run, so a run that is cut short does not always starve the end of the list). A list of
// fewer than two elements is returned as it is; otherwise the result is a new slice.
func Rotate[T any](list []T, k int64) []T {
	if len(list) < 2 {
		return list
	}
	start := int(k % int64(len(list)))
	out := make([]T, 0, len(list))
	out = append(out, list[start:]...)
	return append(out, list[:start]...)
}

// MinuteOf is the number of whole minutes since the Unix epoch at t: the seed that Rotate takes for a sweep that runs
// every minute.
func MinuteOf(t time.Time) int64 { return t.Unix() / 60 }

// First returns the first element of a result that has at least one, or the error that came with it.
func First[T any](s []T, err error) (T, error) {
	if err != nil {
		var zero T
		return zero, err
	}
	return s[0], nil
}

// Group collects the values of the rows under their keys, in the order of the rows.
func Group[T any, K comparable, V any](rows []T, pair func(T) (K, V)) map[K][]V {
	out := map[K][]V{}
	for _, r := range rows {
		k, v := pair(r)
		out[k] = append(out[k], v)
	}
	return out
}

// KeyBy maps the key of each row to the row; of two rows with one key the last one stays.
func KeyBy[T any, K comparable](rows []T, key func(T) K) map[K]T {
	out := make(map[K]T, len(rows))
	for _, r := range rows {
		out[key(r)] = r
	}
	return out
}
